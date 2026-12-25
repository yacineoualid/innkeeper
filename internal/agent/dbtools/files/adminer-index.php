<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0023); changes here are overwritten.
//
// Adminer, signed in only through Innkeeper's one-time tickets
// (signon.php), as a temporary user, to the sites' PostgreSQL cluster.

declare(strict_types=1);

require __DIR__ . '/innkeeper.php';

innkeeper_adminer_session();
if (isset($_SESSION['innkeeper_pending'])) {
    // The ticket's user, signed in by Adminer's own login, here, so that
    // Adminer's links start from its own page.
    $p = $_SESSION['innkeeper_pending'];
    unset($_SESSION['innkeeper_pending']);
    $_GET = [];
    $_POST = ['auth' => ['driver' => 'pgsql', 'server' => INNKEEPER_SERVER, 'username' => $p['user'],
        'password' => $p['password'], 'db' => $p['db'], 'permanent' => '']];
    define('INNKEEPER_SIGNON', true);
}

function adminer_object()
{
    class InnkeeperAdminer extends Adminer\Adminer
    {
        public function name()
        {
            return 'Adminer for Innkeeper';
        }

        public function credentials()
        {
            return [INNKEEPER_SERVER, $_GET['username'] ?? '', Adminer\get_password()];
        }

        public function login($login, $password)
        {
            $u = $_SESSION['innkeeper_users'][$login] ?? null;
            if (Adminer\DRIVER !== 'pgsql' || !is_array($u) || $u['expires'] < time()) {
                return "Open Adminer from Innkeeper's panel.";
            }
            return true;
        }

        // Only the ticket's own login skips Adminer's login token; there
        // is no other login.
        public function verifyLoginToken()
        {
            return !defined('INNKEEPER_SIGNON');
        }

        public function loginForm()
        {
            echo "<p>Open Adminer from Innkeeper's panel.</p>\n";
        }

        public function permanentLogin($create = false)
        {
            return '';
        }

        public function databases($flush = true)
        {
            return $_SESSION['innkeeper_users'][$_GET['username'] ?? '']['databases'] ?? [];
        }

        // No calls to adminer.org: no version check, nothing loaded from it.
        public function csp(array $csp): array
        {
            foreach ($csp as &$c) {
                foreach ($c as $k => $v) {
                    $c[$k] = trim(str_replace('https://www.adminer.org', '', $v));
                    if ($c[$k] === '') {
                        $c[$k] = "'none'";
                    }
                }
            }
            return $csp;
        }
    }

    return new InnkeeperAdminer();
}

require __DIR__ . '/adminer.php';
