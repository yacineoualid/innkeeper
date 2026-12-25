<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0023); changes here are overwritten.

declare(strict_types=1);

// The sites' PostgreSQL cluster (ADR-0023, Q2): the only server Adminer
// reaches, whatever a URL says.
const INNKEEPER_SERVER = '127.0.0.1:5433';

/** Starts Adminer's session the way Adminer itself would. */
function innkeeper_adminer_session(): void
{
    if (session_status() === PHP_SESSION_NONE) {
        session_cache_limiter('');
        session_name('adminer_sid');
        session_set_cookie_params(['lifetime' => 0, 'path' => '/adminer/', 'domain' => '', 'secure' => true, 'httponly' => true, 'samesite' => 'lax']);
        session_start();
    }
}
