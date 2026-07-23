#!/usr/bin/env bash
# Builds a fake WordPress fleet under testdata/fleet so you can run the
# exporter locally without a server. One site is deliberately "compromised".
set -euo pipefail
FLEET="$(dirname "$0")/../testdata/fleet"
rm -rf "$FLEET"

for d in example.com shop.example.net blog.example.org; do
  ROOT="$FLEET/$d/public_html"
  mkdir -p "$ROOT/wp-includes"
  mkdir -p "$ROOT/wp-content/plugins/akismet" "$ROOT/wp-content/plugins/woocommerce"
  mkdir -p "$ROOT/wp-content/themes/twentytwentyfour"
  mkdir -p "$ROOT/wp-content/mu-plugins"
  mkdir -p "$ROOT/wp-content/uploads/2026/07"
  printf '<?php $wp_version = "6.5.2";\n' > "$ROOT/wp-includes/version.php"
  head -c 20000 /dev/urandom > "$ROOT/wp-content/uploads/2026/07/image.jpg"
done

# One site left on an old core version.
printf '<?php $wp_version = "5.9.1";\n' > "$FLEET/blog.example.org/public_html/wp-includes/version.php"

# Compromise indicators on one site.
printf '<?php // backdoor\n' > "$FLEET/shop.example.net/public_html/wp-content/uploads/2026/07/thumb.php"
printf '<?php // loader\n'   > "$FLEET/shop.example.net/public_html/wp-content/mu-plugins/loader.php"

# A directory that is not WordPress and must be ignored.
mkdir -p "$FLEET/static.example.com/public_html"

echo "fixture built at $FLEET"
