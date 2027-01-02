<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0087); changes here are overwritten.
//
// Gives a copy of a WordPress its own wp-config.php, and takes what leads to the
// live site out of the other files with settings:
//
//	cd <the copy>; wp --skip-wordpress eval-file copy-settings.php
//
// The environment has DB_NAME, DB_USER, DB_PASSWORD, WP_SITE, IK_FACTS (the
// folder with the notes on the copy) and, as address.php has them, IK_HOST_FROM, IK_HOST_TO, IK_FOLDER_FROM and IK_FOLDER_TO.

require_once __DIR__ . '/address.php';

(static function (): void {
    $env = static function (string $name): string {
        return (string) getenv($name);
    };
    $changes = innkeeper_changes([$env('IK_HOST_FROM')], $env('IK_HOST_TO'), $env('IK_FOLDER_FROM'), $env('IK_FOLDER_TO'));
    // Folders and addresses, in the files where plugins and people write them.
    foreach (array_merge(['.user.ini', 'php.ini'], glob('*.php'), glob('wp-content/*.php')) as $file) {
        if (!is_file($file) || is_link($file) || filesize($file) > 1 << 20) {
            continue;
        }
        $old = (string) file_get_contents($file);
        $new = innkeeper_change_text($old, $changes);
        if ($new === $old) {
            continue;
        }
        if (file_put_contents($file, $new) !== strlen($new)) {
            WP_CLI::error("$file cannot be written.");
        }
        // It was not somebody who changed it, when the copy is compared later.
        file_put_contents($env('IK_FACTS') . '/ours', "$file\n", FILE_APPEND);
    }

    $config = new WPConfigTransformer('wp-config.php');
    $set = static function (string $name, string $value, bool $raw = false) use ($config): void {
        $config->update('constant', $name, $value, ['raw' => $raw, 'add' => true, 'normalize' => true]);
    };
    $set('DB_NAME', $env('DB_NAME'));
    $set('DB_USER', $env('DB_USER'));
    $set('DB_PASSWORD', $env('DB_PASSWORD'));
    $set('DB_HOST', $env('DB_HOST') ?: 'localhost');
    // WordPress's own word for it. Many plugins heed it, and leave the world alone.
    $set('WP_ENVIRONMENT_TYPE', 'staging');
    $set('DISABLE_WP_CRON', 'true', true);
    // The live site's cache is the live site's. Should the copy get one again, the
    // names in it are its own.
    $set('WP_REDIS_DISABLED', 'true', true);
    $set('WP_CACHE_KEY_SALT', $env('WP_SITE') . ':');
    foreach (['WP_REDIS_PREFIX', 'WP_REDIS_SELECTIVE_FLUSH'] as $name) {
        if ($config->exists('constant', $name)) {
            $config->remove('constant', $name);
        }
    }
    if ($config->exists('constant', 'WP_CACHE')) {
        $set('WP_CACHE', 'false', true);
    }
    // A browser takes no cookie from the copy that is meant for the live site's domain.
    foreach (['COOKIE_DOMAIN', 'ADMIN_COOKIE_PATH', 'COOKIEPATH', 'SITECOOKIEPATH'] as $name) {
        if ($config->exists('constant', $name)) {
            $config->remove('constant', $name);
        }
    }

    // Rules for an address, such as one that leads everybody to www, would lead away
    // from the copy.
    if (is_file('.htaccess') && !is_link('.htaccess')) {
        $rules = (string) file_get_contents('.htaccess');
        $hosts = preg_split('/ +/', $env('IK_HOST_FROM'), -1, PREG_SPLIT_NO_EMPTY);
        $plain = str_replace('\\', '', $rules);
        $leads = stripos($rules, 'HTTP_HOST') !== false || stripos($rules, 'SERVER_NAME') !== false;
        foreach ($hosts as $host) {
            $leads = $leads || stripos($plain, $host) !== false;
        }
        if ($leads) {
            echo "The file .htaccess has rules for the live site's address. The copy has WordPress's own instead.\n";
            rename('.htaccess', '.htaccess-live');
            file_put_contents('.htaccess', <<<'END'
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

END);
        } else {
            file_put_contents('.htaccess', innkeeper_change_text($rules, $changes));
        }
    }
})();
