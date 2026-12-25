<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0027, decision 7); changes here are
// overwritten.
//
// Signs an administrator in to a site's WordPress with a one-time ticket from
// Innkeeper's panel. It answers /.innkeeper/login on every PHP site, runs as
// the site's own user, and lies outside every site. The panel opens it with
// the ticket after the address's #, which browsers do not send; the page's
// script posts it. The agent left what the ticket is for in a file of the
// project's, named by the ticket's SHA-256. PHP 7.4 must run this.

header('Cache-Control: no-store');
header('Referrer-Policy: no-referrer');
header('X-Content-Type-Options: nosniff');
header('X-Robots-Tag: noindex');

/** Sends a page and ends. The script, if any, is the only one that may run. */
$innkeeper_page = function (int $status, string $title, string $text, string $script = ''): void {
    http_response_code($status);
    header('Content-Type: text/html; charset=utf-8');
    header("Content-Security-Policy: default-src 'none'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
        . ($script === '' ? '' : "; script-src 'sha256-" . base64_encode(hash('sha256', $script, true)) . "'"));
    echo '<!doctype html><html lang="en"><head><meta charset="utf-8">',
        '<meta name="viewport" content="width=device-width, initial-scale=1"><title>', $title, '</title></head>',
        '<body><h1>', $title, '</h1><p id="text">', $text, '</p>', $script === '' ? '' : "<script>$script</script>", '</body></html>';
    exit;
};

if (!is_file($_SERVER['DOCUMENT_ROOT'] . '/wp-load.php')) {
    $innkeeper_page(404, 'Not found', 'This site has no WordPress.');
}
if ($_SERVER['REQUEST_METHOD'] !== 'POST') {
    $innkeeper_page(200, 'Signing in to WordPress', 'One moment. If nothing happens, open WordPress from the panel again.', <<<'JS'
const ticket = location.hash.slice(1);
history.replaceState(null, "", location.pathname);
if (/^[A-Za-z0-9_-]{43}$/.test(ticket)) {
  const form = document.createElement("form");
  form.method = "post";
  const input = document.createElement("input");
  input.type = "hidden";
  input.name = "ticket";
  input.value = ticket;
  form.append(input);
  document.body.append(form);
  form.submit();
} else {
  document.getElementById("text").textContent = "Open WordPress from the panel.";
}
JS);
}

$innkeeper_ticket = (function () {
    $ticket = $_POST['ticket'] ?? '';
    if (!is_string($ticket) || preg_match('/^[A-Za-z0-9_-]{43}$/D', $ticket) !== 1) {
        return null;
    }
    // /home/<project>/sites/<site>/public, as the web server's settings have it.
    $file = dirname($_SERVER['DOCUMENT_ROOT'], 3) . '/.innkeeper/wordpress-tickets/' . hash('sha256', $ticket);
    // Of two requests with one ticket, one gets it.
    $taken = $file . '.' . bin2hex(random_bytes(8));
    if (!@rename($file, $taken)) {
        return null;
    }
    $body = @file_get_contents($taken);
    @unlink($taken);
    $t = json_decode((string) $body, true);
    return is_array($t) && (int) ($t['expires'] ?? 0) >= time() && ($t['root'] ?? '') === $_SERVER['DOCUMENT_ROOT']
        && is_string($t['login'] ?? null) ? $t : null;
})();
if ($innkeeper_ticket === null) {
    $innkeeper_page(403, 'This link was used or is too old', 'It works once, for a minute. Open WordPress from the panel again.');
}

// WordPress must be loaded here, outside of any function.
require $_SERVER['DOCUMENT_ROOT'] . '/wp-load.php';
$innkeeper_user = get_user_by('login', $innkeeper_ticket['login']);
if (!$innkeeper_user || !user_can($innkeeper_user, 'manage_options')) {
    $innkeeper_page(403, 'No such administrator', 'WordPress no longer has this administrator. Open it from the panel again.');
}
wp_set_current_user($innkeeper_user->ID, $innkeeper_user->user_login);
wp_set_auth_cookie($innkeeper_user->ID, false, true);
// Plugins that ask for a second factor, or note who signs in, do so here.
do_action('wp_login', $innkeeper_user->user_login, $innkeeper_user);
wp_safe_redirect(admin_url());
exit;
