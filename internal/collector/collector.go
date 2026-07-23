// Package collector implements the prometheus.Collector interface for a
// WordPress fleet.
//
// Design note, and this is the important one:
//
// Walking several hundred WordPress installs takes seconds. Prometheus applies
// a scrape_timeout (10s by default) and a scrape that overruns it is recorded
// as a failure, which shows up as a hole in your graphs exactly when the box is
// busy. So collection does NOT happen during a scrape. A background goroutine
// refreshes a snapshot on its own interval and Collect() copies from that
// snapshot under a read lock, which takes microseconds.
package collector

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/prasul/wpfleet-exporter/internal/wordpress"
)

const namespace = "wpfleet"

// Descriptors. Note the naming: _total is reserved for counters, so current
// counts are plain gauges. promtool lint will complain if you get this wrong.
var (
	upDesc = prometheus.NewDesc(
		namespace+"_up",
		"1 if the last fleet collection completed, 0 otherwise.",
		nil, nil,
	)
	scrapeDurationDesc = prometheus.NewDesc(
		namespace+"_collection_duration_seconds",
		"Duration of the last full fleet collection.",
		nil, nil,
	)
	sitesDiscoveredDesc = prometheus.NewDesc(
		namespace+"_sites_discovered",
		"Number of WordPress installs discovered on this host.",
		nil, nil,
	)

	siteInfoDesc = prometheus.NewDesc(
		namespace+"_site_info",
		"WordPress version as a label. Value is always 1.",
		[]string{"site", "version"}, nil,
	)
	// Deliberately NOT named _up. In Prometheus, "up" means the target was
	// scraped successfully, and anyone reading wpfleet_site_up would reasonably
	// assume it meant the site is serving traffic. It does not. This measures
	// only whether the install was readable on disk.
	siteReadableDesc = prometheus.NewDesc(
		namespace+"_site_readable",
		"1 if this WordPress install was readable on disk during the last collection. This is not an HTTP health check.",
		[]string{"site"}, nil,
	)
	sitePluginsDesc = prometheus.NewDesc(
		namespace+"_site_plugins",
		"Number of plugin directories installed.",
		[]string{"site"}, nil,
	)
	siteThemesDesc = prometheus.NewDesc(
		namespace+"_site_themes",
		"Number of theme directories installed.",
		[]string{"site"}, nil,
	)
	siteMuPluginsDesc = prometheus.NewDesc(
		namespace+"_site_mu_plugins",
		"Number of PHP files in mu-plugins. These auto-load and are invisible in the admin UI, so any unexpected change is worth an alert.",
		[]string{"site"}, nil,
	)
	siteUploadsPHPDesc = prometheus.NewDesc(
		namespace+"_site_uploads_php_files",
		"PHP files under wp-content/uploads. Should always be 0. Anything else is a compromise indicator.",
		[]string{"site"}, nil,
	)
	siteUploadsBytesDesc = prometheus.NewDesc(
		namespace+"_site_uploads_size_bytes",
		"Total size of wp-content/uploads in bytes.",
		[]string{"site"}, nil,
	)

	// Autoloaded options are read and unserialised on every single request.
	// Nothing in WordPress surfaces this number, so it grows unnoticed until
	// the site is mysteriously slow. Under ~100KB is healthy, past ~1MB it is
	// measurably hurting every page load.
	siteAutoloadBytesDesc = prometheus.NewDesc(
		namespace+"_site_autoload_bytes",
		"Total size of autoloaded options, loaded on every request.",
		[]string{"site"}, nil,
	)
	siteAutoloadCountDesc = prometheus.NewDesc(
		namespace+"_site_autoload_options",
		"Number of autoloaded option rows.",
		[]string{"site"}, nil,
	)
	siteAutoloadLargestDesc = prometheus.NewDesc(
		namespace+"_site_autoload_largest_bytes",
		"Size of the single largest autoloaded option. A large value usually points at one badly behaved plugin.",
		[]string{"site"}, nil,
	)
	siteDBReadableDesc = prometheus.NewDesc(
		namespace+"_site_db_readable",
		"1 if the database was queried successfully for this site.",
		[]string{"site"}, nil,
	)
)

// Config controls discovery.
type Config struct {
	Base            string        // e.g. /home/nginx/domains
	DocrootGlob     string        // e.g. public_html
	RefreshInterval time.Duration // how often the background walk runs
	EnableDB        bool          // read wp-config.php and query autoloaded options
	DBTimeout       time.Duration // per-site query budget
}

// Collector holds the cached snapshot and serves it to Prometheus.
type Collector struct {
	cfg Config
	log *slog.Logger

	mu       sync.RWMutex
	sites    []wordpress.Site
	lastOK   bool
	lastTook time.Duration
}

// New returns a Collector and starts its background refresh loop.
func New(cfg Config, log *slog.Logger) *Collector {
	c := &Collector{cfg: cfg, log: log}
	c.refresh() // populate once so the first scrape is not empty
	go c.loop()
	return c
}

// inspectDB reads credentials from wp-config.php and measures autoload bloat.
// Failures are recorded as a metric rather than aborting the whole refresh: one
// site with a rotated password must not blind you to the rest of the fleet.
func (c *Collector) inspectDB(s *wordpress.Site) {
	cfg, err := wordpress.ReadConfig(s.Path)
	if err != nil {
		c.log.Debug("no db config", "site", s.Name, "err", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), c.cfg.DBTimeout)
	defer cancel()

	a, err := wordpress.QueryAutoload(ctx, cfg)
	if err != nil {
		// Never log the DSN or password here.
		c.log.Warn("autoload query failed", "site", s.Name, "err", err)
		return
	}
	s.Autoload = a
	s.DBReadable = true
}

func (c *Collector) loop() {
	t := time.NewTicker(c.cfg.RefreshInterval)
	defer t.Stop()
	for range t.C {
		c.refresh()
	}
}

// refresh performs the expensive fleet walk and swaps in a new snapshot.
func (c *Collector) refresh() {
	start := time.Now()

	sites, err := wordpress.Discover(c.cfg.Base, c.cfg.DocrootGlob)
	if err != nil {
		c.log.Error("discovery failed", "base", c.cfg.Base, "err", err)
		c.mu.Lock()
		c.lastOK = false
		c.lastTook = time.Since(start)
		c.mu.Unlock()
		return
	}

	for i := range sites {
		sites[i].Inspect()
		if c.cfg.EnableDB {
			c.inspectDB(&sites[i])
		}
	}

	took := time.Since(start)
	c.log.Info("fleet collection complete", "sites", len(sites), "duration", took)

	c.mu.Lock()
	c.sites = sites
	c.lastOK = true
	c.lastTook = took
	c.mu.Unlock()
}

// Describe implements prometheus.Collector.
func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	ch <- upDesc
	ch <- scrapeDurationDesc
	ch <- sitesDiscoveredDesc
	ch <- siteInfoDesc
	ch <- siteReadableDesc
	ch <- sitePluginsDesc
	ch <- siteThemesDesc
	ch <- siteMuPluginsDesc
	ch <- siteUploadsPHPDesc
	ch <- siteUploadsBytesDesc
	ch <- siteAutoloadBytesDesc
	ch <- siteAutoloadCountDesc
	ch <- siteAutoloadLargestDesc
	ch <- siteDBReadableDesc
}

// Collect implements prometheus.Collector. This must stay fast: it only reads
// the cached snapshot, it never touches the filesystem.
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	c.mu.RLock()
	sites := c.sites
	lastOK := c.lastOK
	lastTook := c.lastTook
	c.mu.RUnlock()

	g := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...)
	}

	g(upDesc, boolToFloat(lastOK))
	g(scrapeDurationDesc, lastTook.Seconds())
	g(sitesDiscoveredDesc, float64(len(sites)))

	for _, s := range sites {
		g(siteReadableDesc, boolToFloat(s.Readable), s.Name)
		if s.Version != "" {
			g(siteInfoDesc, 1, s.Name, s.Version)
		}
		g(sitePluginsDesc, float64(s.Plugins), s.Name)
		g(siteThemesDesc, float64(s.Themes), s.Name)
		g(siteMuPluginsDesc, float64(s.MuPlugins), s.Name)
		g(siteUploadsPHPDesc, float64(s.UploadsPHP), s.Name)
		g(siteUploadsBytesDesc, float64(s.UploadsSize), s.Name)

		if c.cfg.EnableDB {
			g(siteDBReadableDesc, boolToFloat(s.DBReadable), s.Name)
		}
		if s.Autoload != nil {
			g(siteAutoloadBytesDesc, float64(s.Autoload.Bytes), s.Name)
			g(siteAutoloadCountDesc, float64(s.Autoload.Count), s.Name)
			g(siteAutoloadLargestDesc, float64(s.Autoload.Largest), s.Name)
		}
	}
}

func boolToFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
