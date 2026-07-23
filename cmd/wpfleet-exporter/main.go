// Command wpfleet-exporter exposes WordPress fleet metrics for Prometheus.
//
// It runs on the host that serves the sites, like node_exporter, because the
// interesting signals live in the filesystem and cannot be read over HTTP.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/prasul/wpfleet-exporter/internal/collector"
)

var version = "dev" // overridden at build time via -ldflags

func main() {
	var (
		listen      = flag.String("web.listen-address", ":9684", "Address to serve metrics on.")
		metricsPath = flag.String("web.telemetry-path", "/metrics", "Path to expose metrics on.")
		base        = flag.String("wp.base", "/home/nginx/domains", "Directory containing per-domain directories.")
		docroot     = flag.String("wp.docroot-glob", "public_html", "Glob, relative to each domain directory, that resolves to the webroot.")
		refresh     = flag.Duration("wp.refresh-interval", 5*time.Minute, "How often to walk the fleet. Keep this well above your scrape interval.")
		enableDB    = flag.Bool("wp.enable-db", false, "Read wp-config.php and query autoloaded option size. Requires read access to wp-config.php.")
		dbTimeout   = flag.Duration("wp.db-timeout", 5*time.Second, "Per-site database query budget.")
		showVersion = flag.Bool("version", false, "Print version and exit.")
	)
	flag.Parse()

	if *showVersion {
		fmt.Println("wpfleet-exporter", version)
		return
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	// A fresh registry rather than the default one, so we control exactly what
	// is exposed. Go runtime and process metrics are added deliberately.
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	c := collector.New(collector.Config{
		Base:            *base,
		DocrootGlob:     *docroot,
		RefreshInterval: *refresh,
		EnableDB:        *enableDB,
		DBTimeout:       *dbTimeout,
	}, log)
	reg.MustRegister(c)

	http.Handle(*metricsPath, promhttp.HandlerFor(reg, promhttp.HandlerOpts{
		ErrorHandling: promhttp.ContinueOnError,
	}))
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<html><head><title>wpfleet exporter</title></head>
<body><h1>wpfleet exporter</h1><p><a href="%s">Metrics</a></p></body></html>`, *metricsPath)
	})

	log.Info("listening", "addr", *listen, "base", *base, "refresh", *refresh, "db", *enableDB)
	srv := &http.Server{
		Addr:              *listen,
		ReadHeaderTimeout: 5 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil {
		log.Error("server stopped", "err", err)
		os.Exit(1)
	}
}
