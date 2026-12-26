<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0039); changes here are overwritten.
//
// The panel opens this page with a one-time ticket after the URL's #, which browsers do
// not send. innkeeper-signon.js takes it out of the address bar and posts it to Roundcube,
// where Innkeeper's plugin takes it.

declare(strict_types=1);

header('Content-Type: text/html; charset=utf-8');
header('Cache-Control: no-store');
?>
<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>Opening the webmail</title>
<script src="static.php/program/js/innkeeper-signon.js" defer></script></head>
<body><h1>Opening the webmail</h1><p id="message">If nothing happens, open it again from Innkeeper's panel.</p></body></html>
