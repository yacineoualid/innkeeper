# shellcheck shell=bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Says what WordPress is in WP_ROOT, a site's document root, as JSON (ADR-0027,
# decision 6), after a line with WP_MARK. The agent runs it as the project, in its cage. The site's own
# code runs in it and may print anything, so the answer has a way out of its
# own, and nothing else does.
set -uo pipefail
exec 3>&1 1>/dev/null
# The project's own profile ran before this. It may have printed something, or
# gone elsewhere.
echo "$WP_MARK" >&3
cd -- "$WP_ROOT" || exit
# The agent gives all of this 45 seconds: a site that hangs must leave time to
# read it without its own code.
wp() { timeout --kill-after=1 "$limit" php -d memory_limit=512M -d display_errors=0 -d log_errors=1 -d error_log=/tmp/php-errors "$WP_CLI" --path="$PWD" --no-color "$@"; }
limit=25
export WP_CLI_CACHE_DIR=/tmp/wp-cli WP_CLI_PACKAGES_DIR=/tmp/wp-cli-packages WP_CLI_DISABLE_AUTO_CHECK_UPDATE=1

cat >/tmp/read.php <<'PHP'
<?php
require_once ABSPATH . 'wp-admin/includes/plugin.php';
require_once ABSPATH . 'wp-admin/includes/theme.php';
require_once ABSPATH . 'wp-admin/includes/update.php';
if ( getenv( 'WP_REFRESH' ) ) {
	foreach ( array( 'update_core', 'update_plugins', 'update_themes' ) as $name ) {
		delete_site_transient( $name );
	}
}
// Asks WordPress.org if the last time is half a day ago.
_maybe_update_core();
_maybe_update_plugins();
_maybe_update_themes();
$out  = array(
	'version'  => get_bloginfo( 'version' ),
	'home'     => home_url(),
	'site_url' => site_url(),
	'error'    => (string) getenv( 'WP_ERROR' ),
);
$core = get_core_updates( array( 'dismissed' => true ) );
if ( $core && 'upgrade' === $core[0]->response ) {
	$out['new_version'] = $core[0]->current;
}
$new = get_site_transient( 'update_plugins' );
foreach ( get_plugins() as $file => $data ) {
	$to = $new->response[ $file ] ?? null;
	$out['plugins'][] = array(
		// As WP-CLI names it.
		'name'        => false !== strpos( $file, '/' ) ? dirname( $file ) : basename( $file, '.php' ),
		'title'       => $data['Name'],
		'version'     => $data['Version'],
		// Without a package, as for some that are paid for, only its maker's
		// own way updates it.
		'new_version' => $to && ! empty( $to->package ) ? $to->new_version : '',
		'active'      => is_plugin_active( $file ),
	);
}
$new = get_site_transient( 'update_themes' );
foreach ( wp_get_themes() as $slug => $theme ) {
	$to = $new->response[ $slug ] ?? array();
	$out['themes'][] = array(
		'name'        => (string) $slug,
		'title'       => (string) $theme->get( 'Name' ),
		'version'     => (string) $theme->get( 'Version' ),
		'new_version' => ! empty( $to['package'] ) ? $to['new_version'] : '',
		'active'      => in_array( $slug, array( get_stylesheet(), get_template() ), true ),
	);
}
if ( class_exists( 'Innkeeper_Copy', false ) ) { // ADR-0087
	$out['held'] = Innkeeper_Copy::report();
}
$out['translations'] = array() !== wp_get_translation_updates();
foreach ( get_users( array( 'role' => 'administrator', 'number' => 50, 'orderby' => 'ID' ) ) as $user ) {
	$out['administrators'][] = array( 'login' => $user->user_login, 'display_name' => $user->display_name );
}
file_put_contents( 'php://fd/3', wp_json_encode( $out, JSON_INVALID_UTF8_SUBSTITUTE | JSON_PARTIAL_OUTPUT_ON_ERROR ) );
PHP

wp eval-file /tmp/read.php 2>/tmp/error
status=$? # of its own code
if ((status == 0)); then exit 0; fi
# Its own code does not run. Say why, and read what can be read without it.
if ((status == 124 || status == 137)); then
	WP_ERROR="It did not end within $limit seconds."
else
	# PHP's own words name the file; WordPress says only that there is an error.
	WP_ERROR=$(grep -m1 -oE 'PHP (Fatal|Parse) error.*' /tmp/php-errors || grep -m1 '^Error:' /tmp/error || tail -n 1 /tmp/error)
	WP_ERROR=${WP_ERROR//"$PWD/"/}
fi
export WP_ERROR=${WP_ERROR:-It does not say why.}
limit=12
if wp --skip-plugins --skip-themes eval-file /tmp/read.php 2>/dev/null; then exit 0; fi
# shellcheck disable=SC2016 # PHP's variable
WP_VERSION=$(php -r 'include "wp-includes/version.php"; echo $wp_version;' 2>/dev/null)
export WP_VERSION
php -r 'file_put_contents("php://fd/3", json_encode(array("version" => (string) getenv("WP_VERSION"), "error" => (string) getenv("WP_ERROR")), JSON_INVALID_UTF8_SUBSTITUTE));'
