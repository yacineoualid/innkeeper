<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0023); changes here are overwritten.
//
// Takes a database tool's one-time ticket. The panel opens the tool's
// sign-on page with the ticket after the URL's #, which browsers do not
// send; innkeeper-signon.js posts it here. The agent wrote what the ticket
// gives in a file named by the ticket's SHA-256.

declare(strict_types=1);

const INNKEEPER_TICKETS = '/run/innkeeper/dbtools/tickets';

/** What a valid ticket gives, now spent; null for any other ticket. */
function innkeeper_take_ticket(string $engine): ?array
{
    $ticket = $_POST['ticket'] ?? '';
    if (!is_string($ticket) || preg_match('/^[A-Za-z0-9_-]{43}$/', $ticket) !== 1) {
        return null;
    }
    $path = INNKEEPER_TICKETS . '/' . hash('sha256', $ticket);
    // rename is atomic: of two requests with one ticket, one gets it.
    $claimed = $path . '.taken-' . bin2hex(random_bytes(8));
    if (!@rename($path, $claimed)) {
        return null;
    }
    $body = @file_get_contents($claimed);
    @unlink($claimed);
    $t = $body === false ? null : json_decode($body, true);
    if (!is_array($t) || ($t['engine'] ?? '') !== $engine || (int) ($t['expires'] ?? 0) < time()
        || !is_string($t['user'] ?? null) || !is_string($t['password'] ?? null) || !is_array($t['databases'] ?? null)) {
        return null;
    }
    return $t;
}

/** Sends a page of Innkeeper's own, with a strict content security policy. */
function innkeeper_page(int $status, string $title, string $body, bool $handover): void
{
    http_response_code($status);
    header('Content-Type: text/html; charset=utf-8');
    header("Content-Security-Policy: default-src 'none'; script-src 'self'; style-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'");
    header('Referrer-Policy: no-referrer');
    header('Cache-Control: no-store');
    $t = htmlspecialchars($title, ENT_QUOTES);
    echo "<!DOCTYPE html>\n<html lang=\"en\"><head><meta charset=\"utf-8\"><title>$t</title>";
    if ($handover) {
        echo '<script src="innkeeper-signon.js" defer></script>';
    }
    echo "</head><body><h1>$t</h1><p id=\"message\">", htmlspecialchars($body, ENT_QUOTES), "</p></body></html>\n";
}

/** Handles a sign-on page's request; returns the ticket's grant on a valid POST. */
function innkeeper_signon(string $engine, string $tool): ?array
{
    if (($_SERVER['REQUEST_METHOD'] ?? '') !== 'POST') {
        innkeeper_page(200, "Signing in to $tool", "Signing you in to $tool. If nothing happens, open $tool again from Innkeeper's panel.", true);
        return null;
    }
    $t = innkeeper_take_ticket($engine);
    if ($t === null) {
        innkeeper_page(403, "$tool sign-on link used or expired", "This sign-on link was used already, or has expired: it works once, for a minute. Open $tool again from Innkeeper's panel.", false);
    }
    return $t;
}
