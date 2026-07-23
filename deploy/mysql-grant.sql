-- The exporter only ever runs SELECT against the options table. Give it an
-- account that cannot do anything else, rather than reusing the WordPress
-- credentials it finds in wp-config.php.
--
-- Note: by default the exporter authenticates using the credentials already in
-- wp-config.php. This grant is for the safer setup where you point it at a
-- read-only account instead.

CREATE USER 'wpfleet_ro'@'localhost' IDENTIFIED BY 'change-me';

-- Repeat per database, or use a wildcard if your naming is consistent.
GRANT SELECT ON `wp_%`.* TO 'wpfleet_ro'@'localhost';

FLUSH PRIVILEGES;
