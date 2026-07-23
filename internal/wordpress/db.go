package wordpress

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// DBConfig is the connection detail lifted out of wp-config.php.
type DBConfig struct {
	Name     string
	User     string
	Password string
	Host     string // may include :port
	Prefix   string // $table_prefix, e.g. "wp_"
}

// Autoload holds the numbers that matter for the single most under-monitored
// WordPress performance problem.
//
// Every option row with an autoloading value is read from the database and
// unserialised on EVERY request, including uncached ones. Plugins that store
// large blobs there, and plugins that never clean up after themselves when
// uninstalled, quietly turn every page load into a multi-hundred-kilobyte
// query. Sites routinely accumulate megabytes of it without anyone noticing,
// because nothing in WordPress surfaces the number.
type Autoload struct {
	Bytes   int64 // total length of autoloaded option_value
	Count   int64 // number of autoloaded rows
	Largest int64 // size of the single biggest autoloaded option
}

var (
	defineRE = func(key string) *regexp.Regexp {
		// define( 'DB_NAME', 'value' );  with arbitrary spacing and quote style
		return regexp.MustCompile(`(?i)define\s*\(\s*['"]` + key + `['"]\s*,\s*['"]([^'"]*)['"]`)
	}
	prefixRE = regexp.MustCompile(`\$table_prefix\s*=\s*['"]([^'"]+)['"]`)

	// A table prefix is interpolated into SQL, so it can never be a placeholder.
	// Anything outside this character set is rejected rather than escaped.
	safePrefixRE = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
)

// ReadConfig parses database credentials out of wp-config.php.
//
// wp-config.php is sometimes moved one directory above the webroot as a
// hardening measure, so both locations are checked.
func ReadConfig(root string) (*DBConfig, error) {
	candidates := []string{
		filepath.Join(root, "wp-config.php"),
		filepath.Join(filepath.Dir(root), "wp-config.php"),
	}

	var b []byte
	var err error
	for _, p := range candidates {
		b, err = os.ReadFile(p)
		if err == nil {
			break
		}
	}
	if b == nil {
		return nil, fmt.Errorf("wp-config.php not readable")
	}

	get := func(key string) string {
		if m := defineRE(key).FindSubmatch(b); m != nil {
			return string(m[1])
		}
		return ""
	}

	cfg := &DBConfig{
		Name:     get("DB_NAME"),
		User:     get("DB_USER"),
		Password: get("DB_PASSWORD"),
		Host:     get("DB_HOST"),
		Prefix:   "wp_",
	}
	if m := prefixRE.FindSubmatch(b); m != nil {
		cfg.Prefix = string(m[1])
	}

	if cfg.Name == "" || cfg.User == "" {
		return nil, fmt.Errorf("wp-config.php missing DB_NAME or DB_USER")
	}
	if !safePrefixRE.MatchString(cfg.Prefix) {
		return nil, fmt.Errorf("refusing unsafe table prefix %q", cfg.Prefix)
	}
	if cfg.Host == "" {
		cfg.Host = "localhost"
	}
	return cfg, nil
}

// DSN builds a go-sql-driver connection string.
//
// WordPress writes DB_HOST as either a hostname, host:port, or a socket path,
// so all three shapes are handled here rather than assuming TCP.
func (c *DBConfig) DSN() string {
	base := fmt.Sprintf("%s:%s@", c.User, c.Password)

	// A leading slash means WordPress was pointed at a unix socket.
	if len(c.Host) > 0 && c.Host[0] == '/' {
		return base + fmt.Sprintf("unix(%s)/%s?timeout=5s&readTimeout=10s", c.Host, c.Name)
	}

	host, port, err := net.SplitHostPort(c.Host)
	if err != nil {
		host, port = c.Host, "3306"
	}
	return base + fmt.Sprintf("tcp(%s)/%s?timeout=5s&readTimeout=10s", net.JoinHostPort(host, port), c.Name)
}

// QueryAutoload measures autoloaded option bloat.
//
// The autoload column is not a boolean. WordPress 6.6 introduced additional
// values ('on', 'off', 'auto', 'auto-on', 'auto-off') alongside the original
// 'yes' and 'no'. Matching only on 'yes' silently undercounts on any modern
// install, which is the kind of bug that makes a metric quietly useless, so
// the full set of autoloading values is listed explicitly.
func QueryAutoload(ctx context.Context, cfg *DBConfig) (*Autoload, error) {
	db, err := sql.Open("mysql", cfg.DSN())
	if err != nil {
		return nil, err
	}
	defer db.Close()

	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(30 * time.Second)

	// Table name cannot be parameterised, hence the prefix validation above.
	q := fmt.Sprintf(`
		SELECT
			COALESCE(SUM(LENGTH(option_value)), 0),
			COUNT(*),
			COALESCE(MAX(LENGTH(option_value)), 0)
		FROM %soptions
		WHERE autoload IN ('yes','on','auto','auto-on')`, cfg.Prefix)

	var a Autoload
	row := db.QueryRowContext(ctx, q)
	if err := row.Scan(&a.Bytes, &a.Count, &a.Largest); err != nil {
		return nil, err
	}
	return &a, nil
}
