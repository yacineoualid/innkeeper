<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0039); changes here are overwritten.
//
// Rules sort, mark and delete. They send nothing on, and refuse nothing: Dovecot does not
// know these actions here either.

$config['managesieve_host'] = '127.0.0.1:4190';
$config['managesieve_script_name'] = 'webmail';
$config['managesieve_default'] = '';
$config['managesieve_vacation'] = 1;
$config['managesieve_vacation_interval'] = 3;
$config['managesieve_vacation_addresses_init'] = true;
$config['managesieve_forward'] = 0;
$config['managesieve_raw_editor'] = false;
$config['managesieve_disabled_actions'] = ['redirect', 'redirect_copy', 'reject', 'ereject', 'notify', 'set', 'editheader_add', 'editheader_remove', 'pipe', 'filter', 'execute'];
