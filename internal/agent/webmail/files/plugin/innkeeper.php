<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0039); changes here are overwritten.

require_once '/usr/share/innkeeper/webmail/ticket.php';

/**
 * Signs in: with the mailbox's password, or with a ticket from Innkeeper's panel.
 */
class innkeeper extends rcube_plugin
{
    private ?array $grant = null;

    #[\Override]
    public function init(): void
    {
        $this->add_hook('startup', [$this, 'startup']);
        $this->add_hook('authenticate', [$this, 'authenticate']);
    }

    public function startup(array $args): array
    {
        if ($args['task'] === 'login' && isset($_POST['ticket'])) {
            $this->grant = innkeeper_take_ticket(rcube_db_innkeeper::$tickets);
            $args['action'] = 'login';
        }

        return $args;
    }

    public function authenticate(array $args): array
    {
        if (isset($_POST['ticket'])) {
            // Whoever was signed in before is not any longer.
            rcmail::get_instance()->kill_session();
            $args['valid'] = $this->grant !== null;
            $args['cookiecheck'] = false;
            $args['user'] = $this->grant['user'] ?? '';
            $args['pass'] = $this->grant['password'] ?? '';
            if ($this->grant === null) {
                $args['error'] = 'This link from the panel was used already, or is older than a minute. Open the webmail again from there.';
            }
        }
        // The edge counts who tries passwords by this, so that there is no other way.
        if (($_SERVER['QUERY_STRING'] ?? '') !== '_task=login') {
            $args['abort'] = true;
        }
        rcube_db_innkeeper::$address = strtolower(trim((string) $args['user']));
        if (!isset(rcube_db_innkeeper::$boxes[rcube_db_innkeeper::$address])) {
            // Nobody hears that there is no such mailbox. Dovecot takes as long.
            $args['abort'] = true;
            sleep(2);
        }

        return $args;
    }
}
