<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0087); changes here are overwritten.
//
// Keeps a copy of a WordPress site from disturbing anybody: it sends no mail, runs
// no jobs, charges nobody and is in no search engine. A must-use plugin in the
// copy loads this file, which lies outside every site. PHP 7.4 must run this.
//
// It changes nothing in the copy's database: that can come to the live site, and
// these settings must not come along. And it does something only where the folder
// .innkeeper-copy stands beside the site's own, so that the plugin does no harm
// if somebody takes it to the live site.

// Not at the file's top: there PHP declares a class before it runs the first
// line, and twice is an error.
if (defined('ABSPATH') && !class_exists('Innkeeper_Copy', false) && is_file(dirname(ABSPATH) . '/.innkeeper-copy/about.json')) {
    final class Innkeeper_Copy
    {
        /** How many mails are kept, and how much of each. */
        private const MAILS = 200;
        private const TEXT = 65536;

        /**
         * The ways to pay that can be told not to take money: what the shop calls them,
         * by what their names begin with, and which settings say so. Each was read in
         * the plugin's own code.
         */
        private const TEST = [
            ['Stripe', '/^stripe(_|$)/', ['woocommerce_stripe_settings' => ['testmode', 'yes'], 'woocommerce_stripe_api_settings' => ['mode', 'test']]],
            ['PayPal', '/^(ppcp-|paypal$)/', [
                'woocommerce-ppcp-data-common' => ['sandbox_merchant', true], 'woocommerce-ppcp-settings' => ['sandbox_on', true],
                'woocommerce_paypal_settings' => ['testmode', 'yes'],
            ]],
            ['Mollie', '/^mollie_wc_gateway_/', ['mollie-payments-for-woocommerce_test_mode_enabled' => 'yes']],
            ['WooPayments', '/^woocommerce_payments/', ['woocommerce_woocommerce_payments_settings' => ['test_mode', 'yes']]],
            ['Klarna', '/^(klarna_payments|kco$)/', ['woocommerce_klarna_payments_settings' => ['testmode', 'yes'], 'woocommerce_kco_settings' => ['testmode', 'yes']]],
            ['Amazon Pay', '/^amazon_payments_advanced/', ['woocommerce_amazon_payments_advanced_settings' => ['sandbox', 'yes']]],
            ['Braintree', '/^braintree_(credit_card|paypal)$/', [
                'woocommerce_braintree_credit_card_settings' => ['environment', 'sandbox'], 'woocommerce_braintree_paypal_settings' => ['environment', 'sandbox'],
            ]],
            ['Square', '/^square_/', []], // by the constant below
            ['Payfast', '/^payfast$/', ['woocommerce_payfast_settings' => ['testmode', 'yes']]],
            ['Paystack', '/^paystack/', ['woocommerce_paystack_settings' => ['testmode', 'yes']]],
            ['PayPlug', '/^(payplug|oney_)/', ['woocommerce_payplug_settings' => ['mode', 0]]],
            ['MultiSafepay', '/^multisafepay_/', ['multisafepay_testmode' => '1']],
        ];

        /** Those that take no money by themselves. */
        private const HARMLESS = ['bacs', 'cheque', 'cod'];

        /** What the agent wrote down about the copy. */
        private static array $about = [];
        private static string $folder = '';
        /** The ways to pay that are not offered here: title by name. */
        private static array $held = [];

        public static function start(): void
        {
            self::$folder = dirname(ABSPATH) . '/.innkeeper-copy';
            self::$about = (array) json_decode((string) file_get_contents(self::$folder . '/about.json'), true);
            // For programs that the copy starts, such as the one that sends mail.
            putenv('INNKEEPER_COPY=' . self::$folder);
            self::jobs();
            self::search();
            self::payments();
            self::words();
        }

        private static function jobs(): void
        {
            // Somebody asks for wp-cron.php itself, as a job on the server would.
            if (defined('DOING_CRON') && DOING_CRON && !defined('WP_CLI')) {
                exit;
            }
            if (!defined('DISABLE_WP_CRON')) {
                define('DISABLE_WP_CRON', true);
            }
            remove_action('init', 'wp_cron');
            // WooCommerce's, and those of many other plugins: also what a shop charges each month.
            add_filter('action_scheduler_allow_async_request_runner', '__return_false', PHP_INT_MAX);
            add_filter('action_scheduler_queue_runner_concurrent_batches', static function (): int { return 0; }, PHP_INT_MAX);
            add_filter('woocommerce_webhook_should_deliver', '__return_false', PHP_INT_MAX);
            add_filter('woocommerce_subscriptions_is_duplicate_site', '__return_true', PHP_INT_MAX);
            add_filter('jetpack_is_staging_site', '__return_true', PHP_INT_MAX);
        }

        private static function search(): void
        {
            add_filter('pre_option_blog_public', static function (): string { return '0'; }, PHP_INT_MAX);
            add_action('send_headers', static function (): void {
                header('X-Robots-Tag: noindex, nofollow');
            }, PHP_INT_MAX, 0);
        }

        private static function payments(): void
        {
            foreach (['WCPAY_DEV_MODE', 'WC_SQUARE_SANDBOX', 'EDD_TEST_MODE'] as $name) {
                if (!defined($name)) {
                    define($name, true);
                }
            }
            add_filter('give_is_test_mode', '__return_true', PHP_INT_MAX);
            foreach (self::TEST as [, , $options]) {
                foreach ($options as $option => $value) {
                    if (is_string($value)) {
                        add_filter("pre_option_$option", static function () use ($value): string { return $value; }, PHP_INT_MAX);
                        continue;
                    }
                    add_filter("option_$option", static function ($now) use ($value) {
                        if (is_array($now)) {
                            $now[$value[0]] = $value[1];
                        }
                        return $now;
                    }, PHP_INT_MAX);
                }
            }
            add_filter('woocommerce_payment_gateways', [self::class, 'gateways'], PHP_INT_MAX);
        }

        /** Leaves out the ways to pay that we cannot switch to a test: they would take money, or give some back. */
        public static function gateways($all): array
        {
            $out = [];
            foreach ((array) $all as $gateway) {
                // As WooCommerce does it itself after this.
                if (is_string($gateway) && class_exists($gateway)) {
                    $gateway = new $gateway();
                }
                if (!is_object($gateway) || !isset($gateway->id)) {
                    continue;
                }
                $id = (string) $gateway->id;
                if (self::kind($id) !== 'held') {
                    $out[] = $gateway;
                } elseif (($gateway->enabled ?? '') === 'yes') {
                    self::$held[$id] = self::title($gateway);
                }
            }
            return $out;
        }

        /** "test", "harmless" or "held". */
        private static function kind(string $id): string
        {
            // For whoever has set a plugin's own test mode, and says so in the copy's wp-config.php.
            $allowed = defined('INNKEEPER_COPY_PAYMENTS') ? preg_split('/[\s,]+/', (string) INNKEEPER_COPY_PAYMENTS) : [];
            if (in_array($id, self::HARMLESS, true) || in_array($id, $allowed, true)) {
                return 'harmless';
            }
            return self::known($id) !== '' ? 'test' : 'held';
        }

        private static function known(string $id): string
        {
            foreach (self::TEST as [$name, $pattern]) {
                if (preg_match($pattern, $id)) {
                    return $name;
                }
            }
            return '';
        }

        private static function title($gateway): string
        {
            return wp_strip_all_tags((string) (($gateway->method_title ?? '') ?: ($gateway->title ?? '') ?: $gateway->id));
        }

        /** What the panel shows of the copy. */
        public static function report(): array
        {
            $test = [];
            if (function_exists('WC') && is_callable([WC(), 'payment_gateways'])) {
                foreach (WC()->payment_gateways()->payment_gateways() as $gateway) {
                    $id = (string) $gateway->id;
                    if (($gateway->enabled ?? '') === 'yes' && self::kind($id) === 'test') {
                        $test[self::known($id)] = true;
                    }
                }
            }
            return ['payments_in_test' => array_keys($test), 'payments_held' => array_values(array_unique(self::$held))];
        }

        private static function words(): void
        {
            add_action('wp_footer', static function (): void {
                // Its own colours: a theme may have any. In a corner, so that one sees the page.
                echo '<div role="note" style="all:initial;position:fixed;z-index:99999;left:12px;bottom:12px;max-width:min(22rem,calc(100vw - 24px));'
                    . 'padding:8px 12px;border-radius:8px;background:#1f2328;color:#fff;font:14px/1.4 system-ui,sans-serif;box-shadow:0 2px 8px rgba(0,0,0,.35)">'
                    . esc_html(self::sentence()) . '</div>';
            }, PHP_INT_MAX);
            $notice = static function (): void {
                echo '<div class="notice notice-info"><p>' . esc_html(self::sentence() . ' ' . self::more()) . '</p></div>';
            };
            add_action('admin_notices', $notice, 1);
            add_action('network_admin_notices', $notice, 1);
            add_filter('login_message', static function ($message): string {
                return '<p class="message">' . esc_html(self::sentence()) . '</p>' . $message;
            });
        }

        private static function german(): bool
        {
            return strpos(determine_locale(), 'de') === 0;
        }

        private static function sentence(): string
        {
            $of = (string) (self::$about['address'] ?? '');
            $made = (int) (self::$about['made'] ?? 0);
            $day = $made > 0 ? wp_date((string) get_option('date_format'), $made) : '';
            if (self::german()) {
                return 'Dies ist eine Kopie' . ($of === '' ? '' : " von $of") . ($day === '' ? '.' : ", gemacht am $day.");
            }
            return 'This is a copy' . ($of === '' ? '' : " of $of") . ($day === '' ? '.' : ", made on $day.");
        }

        private static function more(): string
        {
            return self::german()
                ? 'Was Sie hier ändern, ändert die echte Website nicht. Die Kopie verschickt keine E-Mails, und ihre geplanten Aufgaben ruhen.'
                : 'What you change here does not change the live site. The copy sends no mail, and its scheduled jobs rest.';
        }

        /** Keeps a mail that the copy would have sent, and says that all went well. */
        public static function mail($to, $subject, $message, $headers, $attachments): bool
        {
            $atts = apply_filters('wp_mail', compact('to', 'subject', 'message', 'headers', 'attachments'));
            $list = static function ($v, string $by): array {
                return array_values(array_filter(array_map('trim', array_map('strval', is_array($v) ? $v : explode($by, (string) $v)))));
            };
            $from = '';
            $html = strtolower((string) apply_filters('wp_mail_content_type', 'text/plain')) !== 'text/plain';
            $to = $list($atts['to'] ?? '', ',');
            foreach ($list(is_array($atts['headers'] ?? '') ? $atts['headers'] : str_replace("\r", '', (string) ($atts['headers'] ?? '')), "\n") as $header) {
                [$name, $value] = array_map('trim', explode(':', $header, 2)) + [1 => ''];
                switch (strtolower($name)) {
                    case 'from':
                        $from = $value;
                        break;
                    case 'cc':
                    case 'bcc':
                        $to = array_merge($to, $list($value, ','));
                        break;
                    case 'content-type':
                        $html = stripos($value, 'text/plain') === false;
                        break;
                }
            }
            $text = is_string($atts['message'] ?? '') ? (string) ($atts['message'] ?? '') : (string) wp_json_encode($atts['message']);
            $names = array_map('basename', $list($atts['attachments'] ?? [], "\n"));
            self::keep([
                'at' => time(), 'from' => $from !== '' ? $from : (string) apply_filters('wp_mail_from', ''), 'to' => array_slice($to, 0, 50),
                'subject' => (string) ($atts['subject'] ?? ''), 'text' => $html ? self::text($text) : $text, 'attachments' => array_slice($names, 0, 50),
            ]);
            do_action('wp_mail_succeeded', $atts);
            return true;
        }

        /** What one reads in a mail that is a web page, with the addresses of its links. */
        private static function text(string $html): string
        {
            $html = (string) preg_replace('#<(style|script|head|title)\b.*?</\1\s*>#is', '', $html);
            $html = (string) preg_replace('/\s+/', ' ', $html);
            $html = (string) preg_replace_callback('#<a\b[^>]*\bhref\s*=\s*(["\'])(.*?)\1[^>]*>(.*?)</a>#is', static function (array $m): string {
                $text = trim(strip_tags($m[3]));
                return $text === '' || $text === $m[2] ? $m[2] : "$text ($m[2])";
            }, $html);
            $html = (string) preg_replace('#<(br|/p|/h[1-6]|/li|/tr|/div|/table)\b[^>]*>#i', "\n", $html);
            $html = (string) preg_replace('#</t[dh]\s*>#i', '  ', $html);
            $text = html_entity_decode(strip_tags($html), ENT_QUOTES | ENT_HTML5, 'UTF-8');
            return trim((string) preg_replace(['/[ \t]*\n[ \t]*/', '/\n{3,}/'], ["\n", "\n\n"], $text));
        }

        private static function keep(array $mail): void
        {
            $mail['text'] = substr($mail['text'], 0, self::TEXT);
            $folder = self::$folder . '/mail';
            if (!is_dir($folder) && !mkdir($folder, 0700) && !is_dir($folder)) {
                return;
            }
            $name = $folder . '/' . sprintf('%010d-%s', $mail['at'], bin2hex(random_bytes(6)));
            // Whole, or not at all.
            if (file_put_contents("$name.new", (string) wp_json_encode($mail, JSON_INVALID_UTF8_SUBSTITUTE | JSON_PARTIAL_OUTPUT_ON_ERROR)) !== false) {
                rename("$name.new", "$name.json");
            }
            // Those that sendmail kept, too.
            $all = array_merge((array) glob("$folder/*.json"), (array) glob("$folder/*.eml"));
            sort($all);
            foreach (array_slice($all, 0, max(count($all) - self::MAILS, 0)) as $old) {
                unlink($old);
            }
        }
    }

    Innkeeper_Copy::start();

    // Before WordPress makes its own, and before any plugin does: whoever is first
    // has the sending of mail.
    if (!function_exists('wp_mail')) {
        function wp_mail($to, $subject, $message, $headers = '', $attachments = [], $embeds = [])
        {
            return Innkeeper_Copy::mail($to, $subject, $message, $headers, $attachments);
        }
    }
}
