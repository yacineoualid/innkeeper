# shellcheck shell=bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Prepares a new Laravel app in APP_ROOT/app, and what the web serves of it in
# APP_ROOT/public (ADR-0027, decision 9). The agent runs it with bash, as the
# project and in its cage, then moves both into the site's place. Each run
# starts again from nothing. What it prints is what the panel shows: a line for
# each step, and errors.
set -euo pipefail
# The project's own profile ran before this, and may have gone elsewhere: what
# follows empties the folder.
cd -- "$APP_ROOT"
# Nobody else reads the app's own files. The web server reads public, which has
# its group.
umask 027

export COMPOSER_HOME=/tmp/composer COMPOSER_NO_INTERACTION=1 COMPOSER_MEMORY_LIMIT=512M
artisan() { php -d memory_limit=256M artisan --no-ansi --no-interaction "$@"; }

find public -mindepth 1 -delete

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

# Its newest version within one major version: another may need another PHP, or
# other settings than those below. No package runs anything of its own meanwhile.
download() {
	rm -rf app
	php "$COMPOSER_PHAR" create-project "laravel/laravel:^13.0" app --prefer-dist --no-dev --no-scripts --no-plugins --no-progress --quiet
}
echo "Downloading Laravel and its packages."
tries download
cd app

# The database and its user may come a moment after this starts.
php <<'PHP'
<?php
$until = time() + 120;
while (true) {
	try {
		new PDO('mysql:host=localhost;dbname=' . getenv('DB_NAME'), getenv('DB_USER'), getenv('DB_PASSWORD'));
		break;
	} catch (PDOException $e) {
		if (time() >= $until) {
			fwrite(STDERR, 'The database cannot be used: ' . $e->getMessage() . "\n");
			exit(1);
		}
	}
	sleep(1);
}
PHP

echo "Setting up Laravel."
# Laravel's own settings file, with what production and this server need.
php <<'PHP'
<?php
$settings = array(
	'APP_NAME' => getenv('APP_NAME'),
	'APP_ENV' => 'production',
	'APP_KEY' => 'base64:' . base64_encode(random_bytes(32)),
	'APP_DEBUG' => 'false',
	'APP_URL' => getenv('APP_URL'),
	// A file for each day, two weeks of them, and not one that only grows.
	'LOG_STACK' => 'daily',
	'LOG_LEVEL' => 'warning',
	'DB_CONNECTION' => 'mariadb',
	'DB_HOST' => 'localhost',
	'DB_PORT' => '3306',
	'DB_DATABASE' => getenv('DB_NAME'),
	'DB_USERNAME' => getenv('DB_USER'),
	'DB_PASSWORD' => getenv('DB_PASSWORD'),
	'SESSION_SECURE_COOKIE' => 'true',
);
$file = file_get_contents('.env.example');
if ($file === false) {
	fwrite(STDERR, "Laravel came without its settings file.\n");
	exit(1);
}
foreach ($settings as $name => $value) {
	$line = $name . '="' . addcslashes($value, "\"\\$") . '"';
	$file = preg_replace_callback('/^(# ?)?' . $name . '=.*$/m', fn () => $line, $file, 1, $there);
	if (!$there) {
		$file .= $line . "\n";
	}
}
umask(077);
if (file_put_contents('.env', $file) !== strlen($file)) {
	fwrite(STDERR, "The settings file cannot be written.\n");
	exit(1);
}
PHP
# The tables that its sessions, its cache and its queue need.
artisan migrate --force --quiet

# Whatever modes the packages came with.
chmod -R o= .
# Copied, so that each file gets the group of its new folder.
cp -R public/. ../public/
rm -rf public
version=$(artisan --version)
echo "${version/Framework /} is ready."
