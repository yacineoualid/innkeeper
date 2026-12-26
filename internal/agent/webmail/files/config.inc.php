<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0039); changes here are overwritten.
//
// The settings of all projects' webmail. What is a project's own is in a file that the
// pool's environment names.

require_once __DIR__ . '/../plugins/innkeeper/rcube_db_innkeeper.php';

$own = json_decode((string) file_get_contents((string) getenv('INNKEEPER_WEBMAIL')), true) ?: [];
rcube_db_innkeeper::$boxes = $own['boxes'] ?? [];
rcube_db_innkeeper::$dir = ($own['dir'] ?? '') . '/boxes';
rcube_db_innkeeper::$tickets = $own['tickets'] ?? '';

$config = [];

// Each mailbox has a file of its own with its settings and contacts.
$config['db_dsnw'] = 'innkeeper:///';
$config['session_storage'] = 'php';
$config['session_lifetime'] = 60;
$config['des_key'] = $own['secret'] ?? '';
$config['temp_dir'] = ($own['dir'] ?? '') . '/tmp';
$config['log_driver'] = 'syslog';
$config['syslog_id'] = 'innkeeper-webmail';
$config['log_logins'] = true;

// Dovecot and Postfix listen on the loopback for webmail alone. Whoever signs in is
// asked for the same there as from outside.
$config['imap_host'] = '127.0.0.1:143';
$config['imap_vendor'] = 'dovecot';
$config['smtp_host'] = '127.0.0.1:10587';
$config['smtp_user'] = '%u';
$config['smtp_pass'] = '%p';
$config['auto_create_user'] = true;
$config['login_lc'] = 2;
$config['login_autocomplete'] = 2;
// The edge counts wrong passwords, by address. By mailbox, anybody could keep its owner
// out.
$config['login_rate_limit'] = 0;

$config['plugins'] = ['innkeeper', 'archive', 'zipdownload', 'managesieve'];
$config['enable_installer'] = false;
$config['product_name'] = 'Webmail';
$config['support_url'] = '';
$config['useragent'] = 'Webmail';
$config['skin'] = 'elastic';
$config['skins_allowed'] = ['elastic'];
$config['use_https'] = true;
$config['x_frame_options'] = 'sameorigin';
$config['enable_spellcheck'] = false;
$config['mdn_requests'] = 0;
$config['max_message_size'] = '36M';

// Pictures from elsewhere tell their sender that somebody read the message.
$config['show_images'] = 0;

// As Dovecot has them (ADR-0037).
$config['drafts_mbox'] = 'Drafts';
$config['junk_mbox'] = 'Junk';
$config['sent_mbox'] = 'Sent';
$config['trash_mbox'] = 'Trash';
$config['archive_mbox'] = 'Archive';
$config['create_default_folders'] = false;
$config['quota_zero_as_unlimited'] = true;
