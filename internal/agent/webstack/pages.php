<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0088); changes here are overwritten.
//
// Says which pages of a WordPress matter, for looking at them before and after an update:
//
//	wp eval-file pages.php
//
// IK_PATHS are more, one in each line, that somebody has named. With IK_INSIDE=yes it also makes the
// cookies of an administrator, for a look at the dashboard: only in a copy. PHP 7.4 must run this.

if (!function_exists('innkeeper_pages')) {
    function innkeeper_pages(): array
    {
        $pages = [];
        $most = 20;
        $add = static function ($url, $title, string $kind = '') use (&$pages, $most): void {
            $parts = wp_parse_url((string) $url);
            $home = wp_parse_url(home_url());
            if (!is_array($parts) || (isset($parts['host']) && strcasecmp($parts['host'], (string) ($home['host'] ?? '')) !== 0)) {
                return;
            }
            $path = ($parts['path'] ?? '') === '' ? '/' : $parts['path'];
            $path .= isset($parts['query']) ? '?' . $parts['query'] : '';
            if ($path[0] !== '/' || isset($pages[$path]) || count($pages) >= $most) {
                return;
            }
            $title = trim(wp_strip_all_tags(html_entity_decode((string) $title, ENT_QUOTES, 'UTF-8')));
            $pages[$path] = ['path' => $path, 'title' => $title === '' ? $path : $title, 'kind' => $kind];
        };
        $post = static function ($id, string $kind = '') use ($add): void {
            if ((int) $id > 0 && get_post_status((int) $id) === 'publish') {
                $add(get_permalink((int) $id), get_the_title((int) $id), $kind);
            }
        };
        $add(home_url('/'), 'Home');
        foreach (preg_split('/\n/', (string) getenv('IK_PATHS')) as $path) {
            if ($path !== '' && $path[0] === '/') {
                $add($path, $path);
            }
        }

        // A shop: what one can buy, and the way to it.
        $basket = '';
        if (function_exists('wc_get_page_id') && function_exists('wc_get_products')) {
            $buy = null;
            foreach (['total_sales', 'date'] as $by) {
                $found = wc_get_products([
                    'status' => 'publish', 'type' => 'simple', 'stock_status' => 'instock', 'limit' => 10, 'order' => 'DESC',
                    'orderby' => $by === 'date' ? 'date' : 'meta_value_num', 'meta_key' => $by === 'date' ? '' : 'total_sales',
                ]);
                foreach ($found as $product) {
                    if ($product->is_purchasable() && $product->is_in_stock() && $product->is_visible()) {
                        $buy = $product;
                        break 2;
                    }
                }
            }
            $post(wc_get_page_id('shop'));
            if ($buy !== null) {
                $post($buy->get_id());
                $basket = add_query_arg('add-to-cart', $buy->get_id(), '/');
                $post(wc_get_page_id('cart'), 'cart');
                $post(wc_get_page_id('checkout'), 'pay');
            }
            $post(wc_get_page_id('myaccount'));
        }

        // Where there is a form, and what the menus lead to.
        global $wpdb;
        $forms = $wpdb->get_col("SELECT ID FROM {$wpdb->posts} WHERE post_type = 'page' AND post_status = 'publish' AND post_password = ''
            AND (post_content LIKE '%[contact-form%' OR post_content LIKE '%[wpforms%' OR post_content LIKE '%[gravityform%' OR post_content LIKE '%[ninja_form%'
            OR post_content LIKE '%[fluentform%' OR post_content LIKE '%[forminator%' OR post_content LIKE '%wp:contact-form%' OR post_content LIKE '%wp:wpforms%'
            OR post_content LIKE '%wp:jetpack/contact-form%') ORDER BY post_modified DESC LIMIT 3");
        foreach ((array) $forms as $id) {
            $post($id);
        }
        $post(get_option('page_for_posts'));
        $menus = array_filter(array_values((array) get_nav_menu_locations()));
        foreach (array_slice($menus, 0, 2) as $menu) {
            foreach (array_slice((array) wp_get_nav_menu_items((int) $menu), 0, 8) as $item) {
                if (is_object($item) && $item->type !== 'custom' && !empty($item->url)) {
                    $add($item->url, $item->title);
                }
            }
        }
        // And what somebody has worked on last, of each kind that has pages of its own.
        foreach (array_diff((array) get_post_types(['public' => true, 'publicly_queryable' => true, 'show_in_nav_menus' => true]), ['attachment']) + ['page' => 'page'] as $type) {
            foreach (get_posts(['post_type' => $type, 'numberposts' => $type === 'page' ? 4 : 1, 'has_password' => false, 'orderby' => 'modified', 'suppress_filters' => false]) as $one) {
                $post($one->ID);
            }
        }

        $inside = [];
        if (getenv('IK_INSIDE') === 'yes') {
            $admins = get_users(['role' => 'administrator', 'number' => 1, 'orderby' => 'ID']);
            if ($admins) {
                $until = time() + 6 * HOUR_IN_SECONDS;
                $token = WP_Session_Tokens::get_instance($admins[0]->ID)->create($until);
                $inside = [
                    SECURE_AUTH_COOKIE => wp_generate_auth_cookie($admins[0]->ID, $until, 'secure_auth', $token),
                    LOGGED_IN_COOKIE => wp_generate_auth_cookie($admins[0]->ID, $until, 'logged_in', $token),
                ];
                $most += 2;
                $add(admin_url('/'), 'Dashboard', 'inside');
                $add(admin_url('plugins.php'), 'Plugins', 'inside');
            }
        }
        return ['pages' => array_values($pages), 'add' => $basket, 'inside' => (object) $inside];
    }
}

echo wp_json_encode(innkeeper_pages());
