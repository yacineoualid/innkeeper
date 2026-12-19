<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0023); changes here are overwritten.
//
// phpMyAdmin's sign-on: a valid ticket's temporary user goes to
// phpMyAdmin's signon session, which phpMyAdmin then uses.

declare(strict_types=1);

require '/usr/share/innkeeper/dbtools/ticket.php';

$t = innkeeper_signon('mariadb', 'phpMyAdmin');
if ($t === null) {
    exit;
}
session_name('InnkeeperSignon');
session_set_cookie_params(['lifetime' => 0, 'path' => '/phpmyadmin/', 'secure' => true, 'httponly' => true, 'samesite' => 'Strict']);
session_start();
session_regenerate_id(true);
$_SESSION['PMA_single_signon_user'] = $t['user'];
$_SESSION['PMA_single_signon_password'] = $t['password'];
$_SESSION['PMA_single_signon_host'] = 'localhost';
session_write_close();
header('Location: index.php', true, 303);
