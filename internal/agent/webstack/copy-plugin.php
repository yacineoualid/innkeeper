<?php
// SPDX-License-Identifier: AGPL-3.0-only
/**
 * Plugin Name: Innkeeper: this is a copy
 * Description: Keeps this copy of your site from sending mail, running jobs, taking money and being found by search engines. Innkeeper put it here. It does nothing anywhere else.
 * Author: Innkeeper
 */
if (is_readable('/usr/share/innkeeper/wordpress/copy.php')) {
    require '/usr/share/innkeeper/wordpress/copy.php';
}
