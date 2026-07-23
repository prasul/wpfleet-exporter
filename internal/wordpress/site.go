// Package wordpress discovers WordPress installs on disk and reads facts about
// them without invoking PHP or wp-cli. Everything here is filesystem only, so
// the exporter needs no database credentials and no PHP runtime to be useful.
package wordpress

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Site is one WordPress installation on this host.
type Site struct {
	Name string // identifier used as the Prometheus label, e.g. "example.com"
	Path string // absolute path to the webroot

	Version     string
	Plugins     int
	MuPlugins   int
	Themes      int
	UploadsPHP  int   // PHP files under wp-content/uploads. Should always be 0.
	UploadsSize int64 // bytes

	// Populated only when database collection is enabled.
	Autoload   *Autoload
	DBReadable bool

	Readable       bool // the install was readable on disk; NOT an HTTP health check
	ScrapeDuration time.Duration
}

var versionRE = regexp.MustCompile(`\$wp_version\s*=\s*['"]([^'"]+)['"]`)

// Discover walks base one level deep looking for WordPress installs.
//
// The layout assumed here is the Centmin Mod default:
//
//	/home/nginx/domains/<domain>/public_html/
//
// docrootGlob lets you override that for other layouts, e.g. "*/htdocs" or
// just "*" if the webroot is the domain directory itself.
func Discover(base, docrootGlob string) ([]Site, error) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, err
	}

	var sites []Site
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}

		// Resolve the webroot for this domain directory.
		matches, _ := filepath.Glob(filepath.Join(base, e.Name(), docrootGlob))
		for _, root := range matches {
			if !IsWordPress(root) {
				continue
			}
			sites = append(sites, Site{Name: e.Name(), Path: root})
		}
	}
	return sites, nil
}

// IsWordPress reports whether path looks like a WordPress webroot. Checking for
// wp-includes/version.php is more reliable than wp-config.php, which is
// sometimes moved one level above the webroot for hardening.
func IsWordPress(path string) bool {
	if _, err := os.Stat(filepath.Join(path, "wp-includes", "version.php")); err == nil {
		return true
	}
	return false
}

// Inspect fills in the metrics for a single site. It never returns an error:
// a site that cannot be read is reported with Readable false so the failure is
// visible as a metric rather than disappearing into a log.
func (s *Site) Inspect() {
	start := time.Now()
	defer func() { s.ScrapeDuration = time.Since(start) }()

	s.Version = readVersion(s.Path)
	s.Plugins = countDirs(filepath.Join(s.Path, "wp-content", "plugins"))
	s.Themes = countDirs(filepath.Join(s.Path, "wp-content", "themes"))
	s.MuPlugins = countPHPFiles(filepath.Join(s.Path, "wp-content", "mu-plugins"))
	s.UploadsPHP, s.UploadsSize = walkUploads(filepath.Join(s.Path, "wp-content", "uploads"))

	s.Readable = s.Version != ""
}

// readVersion parses $wp_version out of wp-includes/version.php.
// Reading the file directly avoids shelling out to wp-cli, which would fork a
// PHP process per site and make a fleet scan unusably slow.
func readVersion(root string) string {
	b, err := os.ReadFile(filepath.Join(root, "wp-includes", "version.php"))
	if err != nil {
		return ""
	}
	if m := versionRE.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

func countDirs(path string) int {
	entries, err := os.ReadDir(path)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			n++
		}
	}
	return n
}

func countPHPFiles(path string) int {
	entries, err := os.ReadDir(path)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".php") {
			n++
		}
	}
	return n
}

// walkUploads returns the number of PHP files and the total size in bytes.
//
// A PHP file anywhere under uploads is the single highest-signal indicator of
// a compromise on a WordPress site, which is why it gets its own metric rather
// than being folded into a generic file count.
func walkUploads(path string) (phpFiles int, size int64) {
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable subtree, keep going
		}
		if d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			size += info.Size()
		}
		if strings.EqualFold(filepath.Ext(p), ".php") {
			phpFiles++
		}
		return nil
	})
	return phpFiles, size
}
