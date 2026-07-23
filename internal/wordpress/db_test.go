package wordpress

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "public_html")
	os.MkdirAll(root, 0o755)
	if err := os.WriteFile(filepath.Join(root, "wp-config.php"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestReadConfigParsesDefines(t *testing.T) {
	root := writeConfig(t, `<?php
define( 'DB_NAME', 'wp_shop' );
define('DB_USER',"shopuser");
define( 'DB_PASSWORD', 's3cr3t!' );
define( 'DB_HOST', 'localhost:3307' );
$table_prefix = 'xyz_';
`)
	cfg, err := ReadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "wp_shop" || cfg.User != "shopuser" || cfg.Prefix != "xyz_" {
		t.Errorf("bad parse: %+v", cfg)
	}
	if !strings.Contains(cfg.DSN(), "tcp(localhost:3307)") {
		t.Errorf("port not honoured: %s", cfg.DSN())
	}
}

// The table prefix is interpolated into SQL because a table name cannot be a
// placeholder, so a hostile prefix must be rejected outright.
func TestReadConfigRejectsUnsafePrefix(t *testing.T) {
	root := writeConfig(t, `<?php
define( 'DB_NAME', 'wp' );
define( 'DB_USER', 'u' );
$table_prefix = 'wp_; DROP TABLE users;--';
`)
	if _, err := ReadConfig(root); err == nil {
		t.Error("expected unsafe prefix to be rejected")
	}
}

// wp-config.php is often moved one level above the webroot for hardening.
func TestReadConfigFindsParentDirConfig(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "public_html")
	os.MkdirAll(root, 0o755)
	os.WriteFile(filepath.Join(base, "wp-config.php"), []byte(`<?php
define('DB_NAME','above'); define('DB_USER','u');`), 0o644)

	cfg, err := ReadConfig(root)
	if err != nil || cfg.Name != "above" {
		t.Errorf("did not find parent config: %v %+v", err, cfg)
	}
}

func TestDSNHandlesUnixSocket(t *testing.T) {
	c := &DBConfig{User: "u", Password: "p", Name: "db", Host: "/var/lib/mysql/mysql.sock"}
	if !strings.Contains(c.DSN(), "unix(/var/lib/mysql/mysql.sock)") {
		t.Errorf("socket not handled: %s", c.DSN())
	}
}
