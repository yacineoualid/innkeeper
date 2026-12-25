<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0023); changes here are overwritten.
//
// phpMyAdmin signs in only through Innkeeper's one-time tickets
// (signon.php), as a temporary user, to this server's MariaDB.

declare(strict_types=1);

$cfg['blowfish_secret'] = sodium_hex2bin('@SECRET@');

$cfg['Servers'][1]['auth_type'] = 'signon';
$cfg['Servers'][1]['SignonSession'] = 'InnkeeperSignon';
$cfg['Servers'][1]['SignonCookieParams'] = [
    'lifetime' => 0, 'path' => '/phpmyadmin/', 'domain' => '', 'secure' => true, 'httponly' => true, 'samesite' => 'Strict',
];
$cfg['Servers'][1]['SignonURL'] = 'signon.php';
$cfg['Servers'][1]['LogoutURL'] = 'signon.php';
$cfg['Servers'][1]['host'] = 'localhost';
$cfg['Servers'][1]['AllowRoot'] = false;
$cfg['Servers'][1]['AllowNoPassword'] = false;
$cfg['AllowArbitraryServer'] = false;
$cfg['LoginCookieValidity'] = 3600;
$cfg['TempDir'] = '/var/lib/innkeeper/dbtools/tmp';
$cfg['UploadDir'] = '';
$cfg['SaveDir'] = '';
$cfg['VersionCheck'] = false;
$cfg['SendErrorReports'] = 'never';
$cfg['ZeroConf'] = false;
// Innkeeper does not use phpMyAdmin's configuration storage.
$cfg['PmaNoRelation_DisableWarning'] = true;
$cfg['ShowPhpInfo'] = false;
