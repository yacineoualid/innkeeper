# shellcheck shell=bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Prepares WordPress in the folder WP_ROOT (ADR-0027, decision 5).
# The agent runs it with bash, as the project and in its cage, then moves the
# folder into the site's place. Each run starts again from nothing. What it
# prints is what the panel shows: a line for each step, and errors.
set -euo pipefail
# The project's own profile ran before this, and may have gone elsewhere: what
# follows empties the folder.
cd -- "$WP_ROOT"
# The web server reads the files through the folder's group.
umask 027

export WP_CLI_CACHE_DIR=/tmp/wp-cli WP_CLI_PACKAGES_DIR=/tmp/wp-cli-packages WP_CLI_DISABLE_AUTO_CHECK_UPDATE=1
wp() { php -d memory_limit=512M "$WP_CLI" --path="$PWD" --no-color "$@"; }

find . -mindepth 1 -delete

# tries COMMAND...: up to six times, over some two minutes. The network, and those
# who are on it, have faults that last a moment.
tries() {
	local wait
	for wait in 5 10 20 40 60; do
		if "$@"; then return; fi
		echo "That did not work. Trying again in $wait seconds."
		sleep "$wait"
	done
	"$@"
}

echo "Downloading WordPress."
# In English, whatever the language: a third of the languages have no
# WordPress of their own to download, but all have a translation.
tries wp core download --force --quiet
wp core verify-checksums --quiet

if [[ $WP_LANGUAGE != en_US ]]; then
	echo "Downloading the translation."
	WP_VERSION=$(wp core version) wp eval-file --skip-wordpress - <<'PHP'
<?php
// Its first pages are written in the language that it finds when it is set
// up, so the translation must be there before.
$fail = function ( $why ) {
	WP_CLI::error( 'The translation cannot be used: ' . $why );
};
$get = function ( $url, $options = array() ) use ( $fail ) {
	for ( $n = 1; true; $n++ ) {
		try {
			// Without halt_on_error, it says what is wrong instead of ending here.
			$answer = WP_CLI\Utils\http_request( 'GET', $url, null, array(), $options + array( 'timeout' => 120, 'halt_on_error' => false ) );
			if ( 200 === (int) $answer->status_code ) {
				return $answer->body;
			}
			$why = "$url answered $answer->status_code.";
		} catch ( Exception $e ) {
			$why = $e->getMessage();
		}
		if ( 4 === $n ) {
			$fail( $why );
		}
		sleep( $n * 5 );
	}
};
$list = json_decode( $get( 'https://api.wordpress.org/translations/core/1.0/?version=' . rawurlencode( getenv( 'WP_VERSION' ) ) ), true );
$url  = array_column( $list['translations'] ?? array(), 'package', 'language' )[ getenv( 'WP_LANGUAGE' ) ] ?? '';
if ( ! str_starts_with( $url, 'https://downloads.wordpress.org/' ) ) {
	$fail( 'WordPress has none in this language.' );
}
$file = '/tmp/translation.zip';
$get( $url, array( 'filename' => $file ) );
$zip = new ZipArchive();
if ( true !== $zip->open( $file ) || ! $zip->extractTo( 'wp-content/languages' ) ) {
	$fail( 'it cannot be unpacked.' );
}
PHP
fi

# A server's first database takes a while.
echo "Waiting for the database."
php <<'PHP'
<?php
$until = time() + 900;
while (true) {
	try {
		new mysqli('localhost', getenv('DB_USER'), getenv('DB_PASSWORD'), getenv('DB_NAME'));
		exit(0);
	} catch (mysqli_sql_exception $e) {
		if (time() >= $until) {
			fwrite(STDERR, 'The database cannot be used: ' . $e->getMessage() . "\n");
			exit(1);
		}
	}
	sleep(1);
}
PHP

echo "Setting up WordPress."
# Written here and not by WP-CLI, which prints the password it is given.
php <<'PHP'
<?php
$settings = array(
	'DB_NAME' => getenv('DB_NAME'),
	'DB_USER' => getenv('DB_USER'),
	'DB_PASSWORD' => getenv('DB_PASSWORD'),
	'DB_HOST' => 'localhost',
	'DB_CHARSET' => 'utf8mb4',
	'DB_COLLATE' => '',
);
foreach (array('AUTH', 'SECURE_AUTH', 'LOGGED_IN', 'NONCE') as $name) {
	$settings[$name . '_KEY'] = base64_encode(random_bytes(48));
	$settings[$name . '_SALT'] = base64_encode(random_bytes(48));
}
$file = "<?php\n// Written by Innkeeper. It is yours to change.\n\n";
foreach ($settings as $name => $value) {
	$file .= 'define( ' . var_export($name, true) . ', ' . var_export($value, true) . " );\n";
}
$file .= <<<'END'

$table_prefix = 'wp_';

define( 'WP_DEBUG', false );
@SHOP@

/* That's all, stop editing! Happy publishing. */

if ( ! defined( 'ABSPATH' ) ) {
	define( 'ABSPATH', __DIR__ . '/' );
}

require_once ABSPATH . 'wp-settings.php';

END;
umask(077);
// WooCommerce asks for this much. WordPress gives itself 40 MB.
$shop = getenv('WP_SHOP') === '1' ? "define( 'WP_MEMORY_LIMIT', '256M' );\n" : '';
$file = str_replace("@SHOP@\n", $shop, $file);
if (file_put_contents('wp-config.php', $file) !== strlen($file)) {
	fwrite(STDERR, "wp-config.php cannot be written.\n");
	exit(1);
}
PHP

# WordPress makes a random password for the administrator, and WP-CLI prints
# it: nobody is to see it.
wp core install --url="$WP_URL" --title="$WP_TITLE" --admin_user="$WP_ADMIN_USER" \
	--admin_email="$WP_ADMIN_EMAIL" --locale="$WP_LANGUAGE" --skip-email \
	--exec="define( 'WPLANG', getenv( 'WP_LANGUAGE' ) );" >/dev/null
if [[ ${WP_SHOP:-} == 1 ]]; then
	echo "Adding WooCommerce."
	tries wp plugin install woocommerce --quiet
	wp plugin verify-checksums woocommerce --quiet
fi
if [[ $WP_LANGUAGE != en_US ]]; then
	# Those of its themes and plugins. It works without them.
	wp language theme install --all "$WP_LANGUAGE" >/dev/null || true
	wp language plugin install --all "$WP_LANGUAGE" >/dev/null || true
fi
if [[ ${WP_SHOP:-} == 1 ]]; then
	# It makes its pages now, such as the one with all goods, in the language that it finds. The first time, it asks
	# for a table before it makes that, and complains: only if it fails, somebody has to read what it said.
	if ! wp plugin activate woocommerce --quiet 2>/tmp/woocommerce.log; then
		tail -n 3 /tmp/woocommerce.log >&2
		exit 1
	fi
	# Whoever comes to a shop wants its goods.
	goods=$(wp option get woocommerce_shop_page_id)
	[[ $goods =~ ^[1-9][0-9]*$ ]] || {
		echo "WooCommerce has not made the shop's pages." >&2
		exit 1
	}
	wp option update page_on_front "$goods" --quiet
	wp option update show_on_front page --quiet
	# Until its owner opens the shop, WooCommerce tells visitors that it is not open yet. It would turn that on itself, with
	# these two, but only once somebody opens its administration. Until then visitors would find a shop without goods.
	wp option update woocommerce_coming_soon yes --quiet
	wp option update woocommerce_store_pages_only yes --quiet
fi

# Addresses such as /about/ and not /?p=2, as most sites have them.
wp rewrite structure '/%postname%/' --quiet
cat >.htaccess <<'END'
# BEGIN WordPress
<IfModule mod_rewrite.c>
RewriteEngine On
RewriteRule .* - [E=HTTP_AUTHORIZATION:%{HTTP:Authorization}]
RewriteBase /
RewriteRule ^index\.php$ - [L]
RewriteCond %{REQUEST_FILENAME} !-f
RewriteCond %{REQUEST_FILENAME} !-d
RewriteRule . /index.php [L]
</IfModule>
# END WordPress
END

wp core is-installed
echo "WordPress $(wp core version) is ready."
