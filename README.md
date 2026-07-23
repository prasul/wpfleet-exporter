# wpfleet-exporter

A Prometheus exporter for WordPress fleets on LEMP hosts.

Most WordPress monitoring watches one site from the outside and tells you it is
up. This runs on the server, walks every install it finds, and exports the
things that actually predict an incident: stale core versions, mu-plugins
appearing where they should not, and executable PHP sitting in the uploads
directory.

It needs no database credentials, no PHP runtime and no wp-cli. Everything in
the first release is read from the filesystem.

## Quick start

```bash
make run          # builds a fake fleet under testdata/ and starts the exporter
curl localhost:9684/metrics | grep wpfleet
```

Then bring up Prometheus and Grafana against it:

```bash
docker compose -f deploy/docker-compose.yml up
```

Prometheus lands on <http://localhost:9090>, Grafana on <http://localhost:3000>.

## Metrics

| Metric | Type | Labels | Notes |
| --- | --- | --- | --- |
| `wpfleet_up` | gauge | | 1 if the last collection completed |
| `wpfleet_collection_duration_seconds` | gauge | | how long the fleet walk took |
| `wpfleet_sites_discovered` | gauge | | installs found on this host |
| `wpfleet_site_readable` | gauge | site | install readable on disk. **Not** an HTTP check |
| `wpfleet_site_info` | gauge | site, version | always 1, version carried as a label |
| `wpfleet_site_plugins` | gauge | site | plugin directory count |
| `wpfleet_site_themes` | gauge | site | theme directory count |
| `wpfleet_site_mu_plugins` | gauge | site | PHP files in mu-plugins |
| `wpfleet_site_uploads_php_files` | gauge | site | **should always be 0** |
| `wpfleet_site_uploads_size_bytes` | gauge | site | uploads directory size |
| `wpfleet_site_autoload_bytes` | gauge | site | autoloaded options, read every request |
| `wpfleet_site_autoload_options` | gauge | site | autoloaded row count |
| `wpfleet_site_autoload_largest_bytes` | gauge | site | biggest single autoloaded option |
| `wpfleet_site_db_readable` | gauge | site | 1 if the database query succeeded |

The autoload metrics require `-wp.enable-db` and are the reason to bother.

## Three design decisions

**It runs on the host, not against a URL.** The signals worth having live in the
filesystem. You cannot count PHP files in `wp-content/uploads` over HTTP. So
this is deployed per host like `node_exporter`, not as a remote prober.

**Collection is cached, never done during a scrape.** Walking a few hundred
installs takes seconds, and Prometheus gives a scrape 10 seconds by default. A
scrape that overruns is recorded as a failure, so you lose data precisely when
the box is under load. A background goroutine refreshes a snapshot on
`-wp.refresh-interval` and `Collect()` copies from it under a read lock.

**Cardinality is kept deliberately low.** `site` is a label because a fleet is
hundreds of series, which is fine. Plugin *names* are not, because that would be
hundreds of sites times dozens of plugins and tens of thousands of series. If
you need per-plugin detail, that is an audit tool's job, not a metrics endpoint.

## Configuration

```
-web.listen-address     address to serve on           (default :9684)
-web.telemetry-path     metrics path                  (default /metrics)
-wp.base                directory of domain dirs      (default /home/nginx/domains)
-wp.docroot-glob        webroot within each domain    (default public_html)
-wp.refresh-interval    how often to walk the fleet   (default 5m)
-wp.enable-db           read wp-config.php, query autoload  (default false)
-wp.db-timeout          per-site query budget         (default 5s)
```

The defaults match a Centmin Mod layout. For a cPanel host you would use
something like `-wp.base /home -wp.docroot-glob public_html`.

## Alerting

`deploy/alerts.yml` ships the rules that make the metrics worth collecting. The
one that matters most:

```yaml
- alert: WordPressPHPInUploads
  expr: wpfleet_site_uploads_php_files > 0
  for: 2m
  labels: { severity: critical }
```

There is no sensible threshold above zero for that one.

## Autoloaded options

Every row in `wp_options` with an autoloading value is read and unserialised on
every request. Nothing in the WordPress admin surfaces the total, so it grows
unnoticed until the site is inexplicably slow. Under 100KB is healthy. Past 1MB
you are paying for it on every uncached page load.

Two details this gets right that most scripts do not:

WordPress 6.6 added `on`, `off`, `auto`, `auto-on` and `auto-off` to the
`autoload` column. Matching only on `'yes'` silently undercounts on any modern
install, so the full set of autoloading values is matched explicitly.

`$table_prefix` is read from `wp-config.php` rather than assumed to be `wp_`,
and because a table name cannot be a bound parameter it is validated against
`^[A-Za-z0-9_]+$` and rejected otherwise.

## Deployment

This is a daemon, not a cron job. `deploy/systemd/` has a hardened unit file.
Prometheus scrapes it on its own schedule; you never run it by hand.

Database collection reuses the credentials in `wp-config.php` by default. For a
tighter setup, `deploy/mysql-grant.sql` creates a SELECT-only account.

## Status

Filesystem and autoload collection work and are tested. Not yet implemented:
php-fpm pool saturation, nginx request rates, and plugin version checking.
