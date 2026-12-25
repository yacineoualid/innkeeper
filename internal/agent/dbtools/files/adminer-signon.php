<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0023); changes here are overwritten.
//
// Adminer's sign-on: a valid ticket's temporary user waits in Adminer's
// session; index.php signs it in at Adminer's own page.

declare(strict_types=1);

require '/usr/share/innkeeper/dbtools/ticket.php';
require __DIR__ . '/innkeeper.php';

$t = innkeeper_signon('postgresql', 'Adminer');
if ($t === null) {
    exit;
}
innkeeper_adminer_session();
session_regenerate_id(true);
$_SESSION['innkeeper_pending'] = ['user' => $t['user'], 'password' => $t['password'], 'db' => (string) ($t['databases'][0] ?? '')];
$_SESSION['innkeeper_users'][$t['user']] = ['expires' => (int) $t['session_expires'], 'databases' => $t['databases']];
session_write_close();
header('Location: ./', true, 303);
