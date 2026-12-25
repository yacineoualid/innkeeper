<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0032, decision 8); changes here are
// overwritten.
//
// Has the server's page cache forget a WordPress site's pages when something
// changes that visitors see. A must-use plugin in the site loads this file, which
// lies outside every site. PHP 7.4 must run this.
//
// The cache is the edge's. It takes the word only from a program of the site's
// own project, on this server, and asks the kernel whose program it is. So
// nothing secret is sent.

// Not at the file's top: there PHP declares a class before it runs the first
// line, and twice is an error.
if (defined('ABSPATH') && !class_exists('Innkeeper_Page_Cache', false)) {
    final class Innkeeper_Page_Cache
    {
        /** Everything is to go. */
        private static bool $all = false;
        /** The paths whose pages are to go, as keys. */
        private static array $paths = [];

        /** Options that change what visitors see on more than one page. */
        private const OPTIONS = [
            'active_plugins', 'blog_public', 'blogdescription', 'blogname', 'category_base', 'date_format', 'home', 'page_for_posts',
            'page_on_front', 'permalink_structure', 'posts_per_page', 'show_avatars', 'show_on_front', 'sidebars_widgets', 'site_icon', 'siteurl',
            'start_of_week', 'sticky_posts', 'stylesheet', 'tag_base', 'template', 'time_format', 'timezone_string', 'gmt_offset', 'WPLANG',
        ];

        public static function start(): void
        {
            // What is published, changed while it is, or taken away: menus too.
            add_action('transition_post_status', function ($new, $old, $post): void {
                if (($new === 'publish' || $old === 'publish') && $post instanceof WP_Post && $post->post_type !== 'revision') {
                    self::everything();
                }
            }, 10, 3);
            add_action('deleted_post', function ($id, $post = null): void {
                if ($post instanceof WP_Post && $post->post_status === 'publish') {
                    self::everything();
                }
            }, 10, 2);
            foreach ([
                'created_term', 'edited_term', 'delete_term', 'wp_update_nav_menu', 'customize_save_after', 'switch_theme', 'profile_update',
                'deleted_user', 'activated_plugin', 'deactivated_plugin', 'upgrader_process_complete', '_core_updated_successfully',
                'innkeeper_empty_page_cache',
            ] as $action) {
                add_action($action, [self::class, 'everything'], 10, 0);
            }
            add_action('updated_option', function ($name): void {
                if (in_array($name, self::OPTIONS, true) || strncmp((string) $name, 'theme_mods_', 11) === 0 || strncmp((string) $name, 'widget_', 7) === 0) {
                    self::everything();
                }
            }, 10, 1);

            // A comment changes the page that it is on.
            add_action('transition_comment_status', function ($new, $old, $comment): void {
                if ($new === 'approved' || $old === 'approved') {
                    self::post((int) $comment->comment_post_ID);
                }
            }, 10, 3);
            add_action('wp_insert_comment', function ($id, $comment): void {
                if ((string) $comment->comment_approved === '1') {
                    self::post((int) $comment->comment_post_ID);
                }
            }, 10, 2);
            add_action('edit_comment', function ($id): void {
                $comment = get_comment($id);
                if ($comment instanceof WP_Comment && (string) $comment->comment_approved === '1') {
                    self::post((int) $comment->comment_post_ID);
                }
            }, 10, 1);
            // WooCommerce writes stock and prices past the actions above, with
            // every order.
            foreach (['woocommerce_update_product', 'woocommerce_product_set_stock', 'woocommerce_product_set_stock_status'] as $action) {
                add_action($action, function ($product): void {
                    self::post(is_object($product) && method_exists($product, 'get_id') ? (int) $product->get_id() : (int) $product);
                }, 10, 1);
            }

            // Plugins say so of a page that is for one visitor.
            add_action('template_redirect', function (): void {
                if (defined('DONOTCACHEPAGE') && DONOTCACHEPAGE && !headers_sent()) {
                    nocache_headers();
                }
            }, PHP_INT_MAX, 0);
            // Once, when all is written.
            add_action('shutdown', [self::class, 'tell'], PHP_INT_MAX, 0);
        }

        public static function everything(): void
        {
            self::$all = true;
        }

        /** The page of a post, those under it, and the home page. */
        private static function post(int $id): void
        {
            $link = $id > 0 ? get_permalink($id) : false;
            $path = is_string($link) ? wp_parse_url($link, PHP_URL_PATH) : null;
            // Without names in the addresses, all posts are at one path.
            if (!is_string($path) || $path === '' || is_string(wp_parse_url($link, PHP_URL_QUERY))) {
                self::everything();
                return;
            }
            self::$paths[$path] = true;
            self::$paths[wp_parse_url(home_url('/'), PHP_URL_PATH) ?: '/'] = true;
        }

        public static function tell(): void
        {
            $paths = self::$all || count(self::$paths) > 50 ? [] : array_keys(self::$paths);
            if (!self::$all && $paths === [] && self::$paths === []) {
                return;
            }
            self::$all = false;
            self::$paths = [];
            $host = wp_parse_url(home_url(), PHP_URL_HOST);
            if (!is_string($host) || $host === '') {
                return;
            }
            // The edge is on this server. Its certificate is not looked at: nothing
            // secret is sent, and it may still be on its way.
            $to = stream_context_create(['ssl' => ['peer_name' => $host, 'SNI_enabled' => true, 'verify_peer' => false, 'verify_peer_name' => false]]);
            $edge = @stream_socket_client('tls://127.0.0.1:443', $code, $why, 2, STREAM_CLIENT_CONNECT, $to);
            if ($edge === false) {
                return; // no edge here, or none that knows the site: the pages go when their time is over
            }
            stream_set_timeout($edge, 2);
            $body = implode("\n", $paths);
            fwrite($edge, "POST /.innkeeper/cache HTTP/1.1\r\nHost: $host\r\nConnection: close\r\nContent-Type: text/plain\r\nContent-Length: " . strlen($body) . "\r\n\r\n" . $body);
            fgets($edge); // until it is done, so that the next page is a new one
            fclose($edge);
        }
    }

    Innkeeper_Page_Cache::start();
}
