<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0039); changes here are overwritten.

declare(strict_types=1);

/**
 * What a one-time ticket from the panel gives, now spent; null for any other. The agent
 * wrote it in a file that is named by the ticket's SHA-256.
 */
function innkeeper_take_ticket(string $folder): ?array
{
    $ticket = $_POST['ticket'] ?? '';
    if ($folder === '' || !is_string($ticket) || preg_match('/^[A-Za-z0-9_-]{43}$/', $ticket) !== 1) {
        return null;
    }
    $path = $folder . '/' . hash('sha256', $ticket);
    // rename is atomic: of two requests with one ticket, one gets it.
    $claimed = $path . '.taken-' . bin2hex(random_bytes(8));
    if (!@rename($path, $claimed)) {
        return null;
    }
    $body = @file_get_contents($claimed);
    @unlink($claimed);
    $t = $body === false ? null : json_decode($body, true);
    if (!is_array($t) || (int) ($t['expires'] ?? 0) < time() || !is_string($t['user'] ?? null) || !is_string($t['password'] ?? null)) {
        return null;
    }

    return $t;
}
