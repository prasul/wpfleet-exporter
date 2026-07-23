package collector

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

// buildFixture creates a throwaway fleet on disk:
//
//	good.example    clean site
//	hacked.example  one PHP file planted in uploads, one mu-plugin
//	notwp.example   not a WordPress install, must be ignored
func buildFixture(t *testing.T) string {
	t.Helper()
	base := t.TempDir()

	mk := func(site, version string) string {
		root := filepath.Join(base, site, "public_html")
		for _, d := range []string{
			"wp-includes",
			"wp-content/plugins/akismet",
			"wp-content/themes/twentytwentyfour",
			"wp-content/mu-plugins",
			"wp-content/uploads/2026/07",
		} {
			if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		v := "<?php $wp_version = '" + version + "';"
		if err := os.WriteFile(filepath.Join(root, "wp-includes", "version.php"), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
		return root
	}

	mk("good.example", "6.5.2")
	hacked := mk("hacked.example", "6.5.2")

	// The compromise indicators.
	os.WriteFile(filepath.Join(hacked, "wp-content/uploads/2026/07/thumb.php"), []byte("<?php"), 0o644)
	os.WriteFile(filepath.Join(hacked, "wp-content/mu-plugins/loader.php"), []byte("<?php"), 0o644)

	// A directory that is not WordPress and must not be discovered.
	os.MkdirAll(filepath.Join(base, "notwp.example", "public_html"), 0o755)

	return base
}

func newTestCollector(t *testing.T, base string) *Collector {
	t.Helper()
	return New(Config{
		Base:            base,
		DocrootGlob:     "public_html",
		RefreshInterval: time.Hour, // no background churn during the test
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// TestUploadsPHPDetection is the metric that matters most: a PHP file under
// uploads is the strongest single indicator of a compromised WordPress site,
// so it gets an explicit test rather than relying on the broad snapshot below.
func TestUploadsPHPDetection(t *testing.T) {
	c := newTestCollector(t, buildFixture(t))

	want := `
# HELP wpfleet_site_uploads_php_files PHP files under wp-content/uploads. Should always be 0. Anything else is a compromise indicator.
# TYPE wpfleet_site_uploads_php_files gauge
wpfleet_site_uploads_php_files{site="good.example"} 0
wpfleet_site_uploads_php_files{site="hacked.example"} 1
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), "wpfleet_site_uploads_php_files"); err != nil {
		t.Error(err)
	}
}

// TestDiscoveryIgnoresNonWordPress guards against the exporter inventing sites
// out of any directory that happens to sit in the docroot base.
func TestDiscoveryIgnoresNonWordPress(t *testing.T) {
	c := newTestCollector(t, buildFixture(t))

	want := `
# HELP wpfleet_sites_discovered Number of WordPress installs discovered on this host.
# TYPE wpfleet_sites_discovered gauge
wpfleet_sites_discovered 2
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), "wpfleet_sites_discovered"); err != nil {
		t.Error(err)
	}
}

// TestSiteReadable pins the renamed metric. It was wpfleet_site_up, which read
// like an availability check and was not one.
func TestSiteReadable(t *testing.T) {
	c := newTestCollector(t, buildFixture(t))

	want := `
# HELP wpfleet_site_readable 1 if this WordPress install was readable on disk during the last collection. This is not an HTTP health check.
# TYPE wpfleet_site_readable gauge
wpfleet_site_readable{site="good.example"} 1
wpfleet_site_readable{site="hacked.example"} 1
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), "wpfleet_site_readable"); err != nil {
		t.Error(err)
	}
}

// TestVersionLabel confirms we parse version.php rather than shelling out.
func TestVersionLabel(t *testing.T) {
	c := newTestCollector(t, buildFixture(t))

	want := `
# HELP wpfleet_site_info WordPress version as a label. Value is always 1.
# TYPE wpfleet_site_info gauge
wpfleet_site_info{site="good.example",version="6.5.2"} 1
wpfleet_site_info{site="hacked.example",version="6.5.2"} 1
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), "wpfleet_site_info"); err != nil {
		t.Error(err)
	}
}

// TestEmptyBaseDoesNotPanic covers the misconfiguration case: a base directory
// that does not exist should mark the exporter down, not crash it.
func TestEmptyBaseDoesNotPanic(t *testing.T) {
	c := newTestCollector(t, filepath.Join(t.TempDir(), "does-not-exist"))

	want := `
# HELP wpfleet_up 1 if the last fleet collection completed, 0 otherwise.
# TYPE wpfleet_up gauge
wpfleet_up 0
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), "wpfleet_up"); err != nil {
		t.Error(err)
	}
}
