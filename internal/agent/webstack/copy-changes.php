<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0087); changes here are overwritten.
//
// What was changed in a copy of a WordPress site since it was made, and the way of
// that to the live site. It keeps to rows and files: what the live site has got
// meanwhile, such as orders, stays where it is.
//
//	wp --skip-plugins --skip-themes eval-file copy-changes.php
//
// IK_DO says what: "before" and "after" note, in a new copy, what each row was,
// before and after its address was changed. "compare", in the live site, writes
// what was changed in the copy to IK_OUT, as JSON. "check" says whether what
// IK_UNITS names can be brought, and "apply" brings it. IK_FACTS is the folder
// with the notes. PHP 7.4 must run this.

require_once __DIR__ . '/address.php';

if (!class_exists('Innkeeper_Changes', false)) {
    /** One database, with the tables of one site in it. */
    final class Innkeeper_Site_Rows
    {
        /**
         * Tables of what visitors and the site itself do. They are not compared, and
         * nothing of them goes anywhere: an order in a copy is a test.
         */
        private const NOT = '/^(comments|commentmeta|users|usermeta|links|options|wc_orders.*|wc_order_.*|woocommerce_order_.*|woocommerce_sessions|'
            . 'woocommerce_payment_token.*|woocommerce_downloadable_product_permissions|woocommerce_api_keys|woocommerce_log|wc_customer_lookup|wc_download_log|'
            . 'wc_reserved_stock|wc_rate_limits|wc_webhooks|wc_admin_notes|wc_admin_note_actions|wc_stock_notification.*|wc_.*_lookup|wc_ucp_.*|'
            . 'actionscheduler_.*|yoast_.*|rank_math_.*|.*_logs?|.*_sessions?|.*_queue|.*_stats|.*_cache|.*_events|.*_visits|.*_entries|.*_entry_?meta|.*_lead.*|'
            . 'wf[a-z].*|e_submissions.*|e_events|statistics_.*|mollie_pending_payment|rzp_.*|mailpoet_.*|.*_redirects?_logs?)$/i';

        /** Columns that change by themselves, that are counted anew, or that name people, whom each site has its own of. */
        private const LEFT = ['posts' => ['comment_count', 'to_ping', 'pinged', 'post_author'], 'term_taxonomy' => ['count']];

        public string $prefix;
        private array $connection;
        private array $shapes = [];
        public mysqli $db;

        /** @param array $connection host, user, password and name, as wp-config.php has them */
        public function __construct(array $connection, string $prefix)
        {
            $this->connection = $connection;
            $this->prefix = $prefix;
            $this->db = $this->connect();
        }

        public function connect(): mysqli
        {
            [$host, $user, $password, $name] = $this->connection;
            [$host, $more] = explode(':', $host, 2) + [1 => ''];
            $db = new mysqli($host, $user, $password, $name, ctype_digit($more) ? (int) $more : 0, $more !== '' && $more[0] === '/' ? $more : null);
            $db->set_charset('utf8mb4');
            $db->query("SET SESSION sql_mode = ''");
            return $db;
        }

        /** The tables that are compared, without the prefix. */
        public function tables(): array
        {
            $out = [];
            $found = $this->db->query("SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE'"
                . ' AND BINARY LEFT(table_name, ' . strlen($this->prefix) . ") = '" . $this->db->real_escape_string($this->prefix) . "'");
            foreach ($found->fetch_all(MYSQLI_NUM) as [$name]) {
                $name = substr($name, strlen($this->prefix));
                if (!preg_match(self::NOT, $name) && $this->shape($name)['keys'] !== []) {
                    $out[] = $name;
                }
            }
            sort($out);
            return $out;
        }

        public function table(string $name): string
        {
            return '`' . str_replace('`', '``', $this->prefix . $name) . '`';
        }

        /** What a table looks like: its keys, whether that is one number, all columns, and those that are compared. */
        public function shape(string $name): array
        {
            if (!isset($this->shapes[$name])) {
                $s = ['keys' => [], 'number' => false, 'columns' => [], 'compared' => []];
                foreach ($this->db->query('SHOW COLUMNS FROM ' . $this->table($name))->fetch_all(MYSQLI_ASSOC) as $c) {
                    if (stripos($c['Extra'], 'generated') !== false) {
                        continue;
                    }
                    $s['columns'][] = $c['Field'];
                    if ($c['Key'] === 'PRI') {
                        $s['keys'][$c['Field']] = (bool) preg_match('/int/i', $c['Type']);
                    } elseif (!in_array($c['Field'], self::LEFT[$name] ?? [], true)) {
                        $s['compared'][] = $c['Field'];
                    }
                }
                $s['number'] = array_values($s['keys']) === [true];
                $this->shapes[$name] = $s;
            }
            return $this->shapes[$name];
        }

        public function has(string $name): bool
        {
            $name = $this->db->real_escape_string(addcslashes($this->prefix . $name, '\\%_'));
            return $this->db->query("SHOW TABLES LIKE '$name'")->num_rows === 1;
        }

        private static function quoted(string $column): string
        {
            return '`' . str_replace('`', '``', $column) . '`';
        }

        /**
         * All rows, as their key and a short hash of some columns, in the order of the
         * key if that is a number. The database does the work, on a connection of its
         * own, as others are read at the same time.
         */
        public function hashes(string $name, array $columns): Generator
        {
            $s = $this->shape($name);
            $keys = [];
            foreach ($s['keys'] as $k => $number) {
                $keys[] = $number ? self::quoted($k) : "CONCAT('x', HEX(CAST(" . self::quoted($k) . ' AS BINARY)))';
            }
            $values = array_map(static function (string $c): string {
                return "COALESCE(CAST(" . self::quoted($c) . " AS BINARY), x'00')";
            }, $columns);
            $order = $s['number'] ? ' ORDER BY ' . $keys[0] : '';
            $db = $this->connect();
            $db->real_query("SELECT CONCAT_WS('-', " . implode(', ', $keys) . "), LEFT(MD5(CONCAT_WS(x'1f', 'r'" . ($values ? ', ' . implode(', ', $values) : '') . ')), 12) FROM '
                . $this->table($name) . $order);
            $rows = $db->use_result();
            while ($row = $rows->fetch_row()) {
                yield $row[0] => (string) $row[1];
            }
            $rows->free();
            $db->close();
        }

        /** The condition that finds rows by their keys. */
        public function where(string $name, array $keys): string
        {
            $s = $this->shape($name);
            if ($s['number']) {
                return self::quoted(array_key_first($s['keys'])) . ' IN (' . implode(', ', array_map(static function ($k): string { return (string) (int) $k; }, $keys)) . ')';
            }
            $any = [];
            foreach ($keys as $key) {
                $all = [];
                foreach (array_combine(array_keys($s['keys']), explode('-', $key)) as $column => $value) {
                    $all[] = $value !== '' && $value[0] === 'x'
                        ? 'CAST(' . self::quoted($column) . " AS BINARY) = x'" . preg_replace('/[^0-9A-F]/i', '', $value) . "'"
                        : self::quoted($column) . ' = ' . (int) $value;
                }
                $any[] = '(' . implode(' AND ', $all) . ')';
            }
            return '(' . implode(' OR ', $any) . ')';
        }

        /** The key of a row that was read whole. */
        public function keyOf(string $name, array $row): string
        {
            $out = [];
            foreach ($this->shape($name)['keys'] as $column => $number) {
                $out[] = $number ? (string) $row[$column] : 'x' . strtoupper(bin2hex((string) $row[$column]));
            }
            return implode('-', $out);
        }

        /** Whole rows, by their keys, some hundred at a time. */
        public function rows(string $name, array $keys, array $columns = []): Generator
        {
            $list = $columns === [] ? '*' : implode(', ', array_map([self::class, 'quoted'], array_merge(array_keys($this->shape($name)['keys']), $columns)));
            foreach (array_chunk($keys, 200) as $some) {
                foreach ($this->db->query("SELECT $list FROM " . $this->table($name) . ' WHERE ' . $this->where($name, $some))->fetch_all(MYSQLI_ASSOC) as $row) {
                    yield $this->keyOf($name, $row) => $row;
                }
            }
        }

        /** One value of the options, or null. */
        public function option(string $name): ?string
        {
            $row = $this->db->query('SELECT option_value FROM ' . $this->table('options') . " WHERE option_name = '" . $this->db->real_escape_string($name) . "'")->fetch_row();
            return $row ? (string) $row[0] : null;
        }

        /** All options, by name, but for those that no one brings anywhere. */
        public function options(): array
        {
            $out = [];
            foreach ($this->db->query('SELECT option_name, option_value FROM ' . $this->table('options')) as $row) {
                if (!preg_match(Innkeeper_Changes::NO_OPTION, $row['option_name'])) {
                    $out[$row['option_name']] = (string) $row['option_value'];
                }
            }
            return $out;
        }

        /** Writes a row in the place of that with its key. */
        public function put(string $name, array $row): void
        {
            $columns = array_map([self::class, 'quoted'], array_keys($row));
            $values = array_map(function ($v): string {
                return $v === null ? 'NULL' : "'" . $this->db->real_escape_string($v) . "'";
            }, array_values($row));
            $this->db->query('REPLACE INTO ' . $this->table($name) . ' (' . implode(', ', $columns) . ') VALUES (' . implode(', ', $values) . ')');
        }
    }

    final class Innkeeper_Changes
    {
        /** Options that belong to one site, or that change by themselves. */
        public const NO_OPTION = '/^(_(site_)?transient_|cron$|rewrite_rules$|siteurl$|home$|blog_public$|recently_|active_plugins$|template$|stylesheet$|current_theme$|'
            . 'uninstall_plugins$|fresh_site$|can_compress_scripts$|auto_core_update|action_scheduler|as_has_wp|woocommerce_(admin_install|queue|newly|inbox|marketplace|maxmind)|'
            . 'wc_(blocks|remote|pending|admin)|jetpack_|fs_|mollie-wc-|innkeeper)|(^|_|-)(db_?)?(version|schema)(_|-|$)|_lock$|\.lock$|licen[sc]e|nonce|_cache(_|$)|(^|_)last_|'
            . 'timestamp|_installed(_|$)|_activat|_secret|_token|_count$|_queue$|_notices?$|_children$|^theme_switched$|_batch(_|$)|_cron$|_hash$|_at$|_tracked|_tracks|new-install|'
            . '_has_published_|_regenerate/i';

        /** How the site looks. */
        private const LOOK = '/^(theme_mods_|widget_|sidebars_widgets$|nav_menu_options$|blogname$|blogdescription$|site_icon$|site_logo$|show_on_front$|page_on_front$|page_for_posts$|'
            . 'elementor_active_kit$|woocommerce_\w+_page_id$)/';
        private const LOOK_POSTS = ['wp_template', 'wp_template_part', 'wp_global_styles', 'wp_navigation', 'wp_font_family', 'wp_font_face', 'custom_css', 'nav_menu_item'];

        /** Posts that are none of somebody's work: what WordPress keeps of it, orders, and what visitors wrote into forms. */
        private const NO_POSTS = ['revision', 'customize_changeset', 'oembed_cache', 'user_request', 'scheduled-action', 'flamingo_inbound', 'flamingo_contact',
            'flamingo_outbound', 'feedback', 'nf_sub', 'elementor_snippet', 'shop_order', 'shop_order_refund', 'shop_order_placehold', 'shop_subscription', 'edd_payment',
            'give_payment', 'mc4wp-form-log'];

        /** What the live site knows better of a page or product that it has already. */
        private const NO_META = ['_edit_lock', '_edit_last', '_stock', '_stock_status', 'total_sales', '_wc_review_count', '_wc_average_rating', '_wc_rating_count',
            '_pingme', '_encloseme'];

        /** Files that are a site's own, or that come anew by themselves. */
        private const NO_FILE = '~^(wp-config\.php|\.htaccess.*|\.user\.ini|php\.ini|\.maintenance|error_log|wordfence-waf\.php)$|^\.well-known/|'
            . '^wp-content/(cache|upgrade|upgrade-temp-backup|updraft|ai1wm-backups|backups-dup-lite|backups-dup-pro|wpvividbackups|wflogs|debug\.log|object-cache\.php|advanced-cache\.php|db\.php)(/|$)|'
            . '^wp-content/mu-plugins/innkeeper-|^wp-content/uploads/(wc-logs|elementor/css|cache|mailpoet|wp-personal-data-exports|sucuri|backup[^/]*)/|\.log$~';

        /** By what one sees that two rows with the same number are the same thing, which both sites have. */
        private const SELF = ['posts' => ['guid'], 'postmeta' => ['post_id', 'meta_key'], 'terms' => ['slug'], 'term_taxonomy' => ['term_id', 'taxonomy'],
            'termmeta' => ['term_id', 'meta_key']];

        private const MOST = 500;

        private string $facts;
        private Innkeeper_Site_Rows $live;
        private ?Innkeeper_Site_Rows $copy = null;
        private array $changes = [];
        /** What there is to bring, by its name: see unit(). */
        private array $units = [];
        /** Rows that have the number of something else on the live site, as "table number". */
        private array $clashes = [];
        /** Tables that cannot be compared any more. */
        private array $skipped = [];
        /** Rows to bring, by table: [key, state, unit]. */
        private array $rows = [];

        public function __construct(string $facts, Innkeeper_Site_Rows $live)
        {
            $this->facts = $facts;
            $this->live = $live;
        }

        /* In a new copy. */

        /** Notes what each row is, as the live site has it: the address is not changed yet. */
        public function before(): void
        {
            $folder = "$this->facts/rows";
            if (!is_dir($folder)) {
                mkdir($folder, 0700);
            }
            array_map('unlink', (array) glob("$folder/*"));
            foreach ($this->live->tables() as $table) {
                // What is made in the copy gets numbers that the live site will not give for
                // a while: both can have it then.
                $this->numbers($table);
                $out = fopen("$folder/$table", 'wb');
                // With the columns: a later Innkeeper may compare others, or a plugin add some.
                $columns = $this->live->shape($table)['compared'];
                fwrite($out, json_encode($columns) . "\n");
                foreach ($this->live->hashes($table, $columns) as $key => $hash) {
                    fwrite($out, "$key\t$hash\n");
                }
                fclose($out);
            }
            $options = '';
            foreach ($this->live->options() as $name => $value) {
                $options .= json_encode([$name, md5($value)], JSON_INVALID_UTF8_SUBSTITUTE) . "\n";
            }
            file_put_contents("$this->facts/options", $options);
            file_put_contents("$this->facts/active", json_encode($this->active($this->live)));
        }

        private function numbers(string $table): void
        {
            $s = $this->live->shape($table);
            if (!$s['number']) {
                return;
            }
            $column = '`' . array_key_first($s['keys']) . '`';
            $top = (int) $this->live->db->query("SELECT COALESCE(MAX($column), 0) FROM " . $this->live->table($table))->fetch_row()[0];
            // A shop's orders are counted with its pages: a small step there.
            $step = $table === 'posts' ? max(1000, (int) ($top / 20)) : max(10000, (int) ($top / 4));
            $next = (int) (ceil(($top + $step) / 1000) * 1000);
            try {
                $this->live->db->query('ALTER TABLE ' . $this->live->table($table) . " AUTO_INCREMENT = $next");
            } catch (mysqli_sql_exception $e) {
                unset($e); // a small number, or one that is given by somebody else
            }
        }

        /** Notes what each row is now that it has the copy's address, where that is something else. */
        public function after(): void
        {
            foreach ($this->live->tables() as $table) {
                $file = "$this->facts/rows/$table";
                if (!is_file($file)) {
                    continue;
                }
                $number = $this->live->shape($table)['number'];
                $columns = $this->notedColumns($table);
                $now = $number ? $this->live->hashes($table, $columns) : new ArrayIterator(iterator_to_array($this->live->hashes($table, $columns)));
                $out = fopen("$file.new", 'wb');
                fwrite($out, json_encode($columns) . "\n");
                foreach ($this->noted($table) as $key => [$hash]) {
                    if ($number) {
                        while ($now->valid() && (int) $now->key() < (int) $key) {
                            $now->next();
                        }
                        $is = $now->valid() && (string) $now->key() === (string) $key ? $now->current() : $hash;
                    } else {
                        $is = $now[$key] ?? $hash;
                    }
                    fwrite($out, $is === $hash ? "$key\t$hash\n" : "$key\t$hash\t$is\n");
                }
                fclose($out);
                rename("$file.new", $file);
            }
            // The options are few: what each is in the copy is noted as it is.
            $now = $this->live->options();
            $lines = '';
            foreach ($this->notedOptions() as $name => [$was]) {
                $lines .= json_encode([$name, $was, md5($now[$name] ?? '')], JSON_INVALID_UTF8_SUBSTITUTE) . "\n";
            }
            file_put_contents("$this->facts/options", $lines);
        }

        private function notedColumns(string $table): array
        {
            $in = fopen("$this->facts/rows/$table", 'rb');
            $columns = json_decode((string) fgets($in), true);
            fclose($in);
            return (array) $columns;
        }

        /** The notes on a table: [the live site's, the copy's] by key. */
        private function noted(string $table): Generator
        {
            $in = fopen("$this->facts/rows/$table", 'rb');
            fgets($in); // the columns
            while (($line = fgets($in)) !== false) {
                $parts = explode("\t", rtrim($line, "\n"));
                yield $parts[0] => [$parts[1] ?? '', $parts[2] ?? $parts[1] ?? ''];
            }
            fclose($in);
        }

        private function notedOptions(): array
        {
            $out = [];
            foreach ((array) file("$this->facts/options", FILE_IGNORE_NEW_LINES) as $line) {
                $parts = json_decode($line, true);
                $out[$parts[0]] = [$parts[1], $parts[2] ?? $parts[1]];
            }
            return $out;
        }

        private function active(Innkeeper_Site_Rows $site): array
        {
            $plugins = @unserialize((string) $site->option('active_plugins'), ['allowed_classes' => false]);
            return ['plugins' => array_values((array) $plugins), 'template' => (string) $site->option('template'), 'stylesheet' => (string) $site->option('stylesheet')];
        }

        /* Between the two. */

        /** @param array $changes what turns the copy's addresses into those of the live site */
        public function compare(Innkeeper_Site_Rows $copy, string $liveFolder, string $copyFolder, array $changes, string $lists): void
        {
            $this->copy = $copy;
            $this->changes = $changes;
            $this->compareFiles($liveFolder, $copyFolder, $lists);
            $this->compareActive($copyFolder);
            foreach ($copy->tables() as $table) {
                $this->compareTable($table);
            }
            $this->compareOptions();
            $this->nameThem($liveFolder, $copyFolder);
        }

        /** A thing that one can bring, as people know it. */
        private function &unit(string $id, string $kind): array
        {
            if (!isset($this->units[$id])) {
                $this->units[$id] = ['id' => $id, 'kind' => $kind, 'title' => '', 'type' => '', 'state' => '', 'from' => '', 'to' => '', 'count' => 0, 'live_changed' => false,
                    'active' => '', 'clash' => false, 'files' => [], 'names' => []];
            }
            return $this->units[$id];
        }

        /** What a thing is after one more part of it: one that was only added is new, and so on. */
        private static function joined(string $was, string $now): string
        {
            return $was === '' || $was === $now ? $now : 'changed';
        }

        private static function unitOfFile(string $path): array
        {
            if (preg_match('~^wp-content/plugins/([^/]+?)(\.php)?(/|$)~', $path, $m)) {
                return ["plugin:$m[1]", 'plugin'];
            }
            if (preg_match('~^wp-content/themes/([^/]+)/~', $path, $m)) {
                return ["theme:$m[1]", 'theme'];
            }
            if (strpos($path, 'wp-content/uploads/') === 0) {
                return ['pictures', 'pictures'];
            }
            if (strpos($path, 'wp-content/languages/') === 0) {
                return ['translations', 'translations'];
            }
            if (preg_match('~^(wp-admin/|wp-includes/|wp-[a-z-]+\.php$|(index|xmlrpc)\.php$|license\.txt$|readme\.html$)~', $path)) {
                return ['core', 'core'];
            }
            $parts = explode('/', $path);
            $top = $parts[0] === 'wp-content' ? implode('/', array_slice($parts, 0, 2)) : $parts[0];
            return ["files:$top", 'files'];
        }

        /** Files as `find` listed them: size, time and name. */
        private static function listed(string $file): array
        {
            $out = [];
            foreach (explode("\0", (string) file_get_contents($file)) as $entry) {
                $parts = explode("\t", $entry, 3);
                if (count($parts) === 3 && !preg_match(self::NO_FILE, $parts[2])) {
                    $out[$parts[2]] = "$parts[0]\t$parts[1]";
                }
            }
            return $out;
        }

        private function compareFiles(string $live, string $copy, string $lists): void
        {
            $was = self::listed("$this->facts/files");
            $here = self::listed("$lists/live");
            $there = self::listed("$lists/copy");
            // What the copying changed itself, or put in the place of a link.
            $ours = is_file("$this->facts/ours") ? (array) file("$this->facts/ours", FILE_IGNORE_NEW_LINES | FILE_SKIP_EMPTY_LINES) : [];
            $mine = static function (string $path) use ($ours): bool {
                foreach ($ours as $o) {
                    if ($path === $o || strpos($path, "$o/") === 0) {
                        return true;
                    }
                }
                return false;
            };
            $moved = [];
            foreach ($here + $was as $path => $_) {
                if (($here[$path] ?? null) !== ($was[$path] ?? null)) {
                    $moved[self::unitOfFile($path)[0]] = true;
                }
            }
            foreach ($there + $was as $path => $_) {
                $now = $there[$path] ?? null;
                $then = $was[$path] ?? null;
                $path = (string) $path;
                if ($now === $then || $mine($path) || $now === ($here[$path] ?? null)) {
                    continue; // nobody touched it, or the live site has the same already
                }
                if ($now !== null && isset($here[$path]) && filesize("$live/$path") === filesize("$copy/$path") && md5_file("$live/$path") === md5_file("$copy/$path")) {
                    continue;
                }
                [$id, $kind] = self::unitOfFile($path);
                $state = $now === null ? 'removed' : ($then === null ? 'added' : 'changed');
                if ($kind === 'pictures' && $state === 'removed') {
                    continue; // the live site keeps its pictures: a page may need them
                }
                $unit = &$this->unit($id, $kind);
                $unit['files'][] = [$path, $state];
                $unit['count']++;
                $unit['state'] = self::joined($unit['state'], $state);
                // A plugin is one thing. Elsewhere, each file is.
                $one = in_array($kind, ['core', 'plugin', 'theme'], true);
                $unit['live_changed'] = $unit['live_changed'] || ($one ? isset($moved[$id]) : ($here[$path] ?? null) !== $then);
                unset($unit);
            }
        }

        /** What was turned on or off in the copy. */
        private function compareActive(string $copyFolder): void
        {
            $was = json_decode((string) file_get_contents("$this->facts/active"), true) ?: ['plugins' => [], 'template' => '', 'stylesheet' => ''];
            $now = $this->active($this->copy);
            $live = $this->active($this->live);
            foreach (['on' => array_diff($now['plugins'], $was['plugins'], $live['plugins']), 'off' => array_intersect(array_diff($was['plugins'], $now['plugins']), $live['plugins'])] as $state => $files) {
                foreach ($files as $file) {
                    [$id, $kind] = self::unitOfFile("wp-content/plugins/$file");
                    $unit = &$this->unit($id, $kind);
                    $unit['active'] = $state;
                    $unit['names'][] = $file;
                    $unit['state'] = $unit['state'] ?: 'changed';
                    unset($unit);
                }
            }
            if ($now['stylesheet'] !== $was['stylesheet'] && $now['stylesheet'] !== $live['stylesheet'] && preg_match('/^[\w.-]+$/', $now['stylesheet'])) {
                $unit = &$this->unit('theme:' . $now['stylesheet'], 'theme');
                $unit['active'] = 'on';
                $unit['state'] = $unit['state'] ?: 'changed';
                $unit['live_changed'] = $unit['live_changed'] || $live['stylesheet'] !== $was['stylesheet'];
                unset($unit);
            }
        }

        /** The rows of a table that were changed in the copy, as [key, state, changed on the live site]. */
        private function changedRows(string $table): array
        {
            $out = [];
            $judge = static function ($key, ?array $note, ?string $now, ?string $live) use (&$out): void {
                if ($note === null ? $now === null : $now === $note[1]) {
                    return; // nobody touched it in the copy
                }
                if ($now === null && $live === null) {
                    return; // gone from both
                }
                $out[] = [(string) $key, $note === null ? 'added' : ($now === null ? 'removed' : 'changed'), $live !== ($note[0] ?? null)];
            };
            $there = $this->live->has($table);
            if (!is_file("$this->facts/rows/$table")) {
                // A plugin of the copy has made it.
                foreach ($this->copy->hashes($table, []) as $key => $_) {
                    $out[] = [(string) $key, 'added', $there];
                }
                return $out;
            }
            if (!$there) {
                return [];
            }
            $columns = $this->notedColumns($table);
            if (array_diff($columns, $this->copy->shape($table)['columns']) !== [] || array_diff($columns, $this->live->shape($table)['columns']) !== []) {
                $this->skipped[] = $table; // an update has taken a column away
                return [];
            }
            if (!$this->copy->shape($table)['number']) {
                $live = iterator_to_array($this->live->hashes($table, $columns));
                $noted = iterator_to_array($this->noted($table));
                $now = iterator_to_array($this->copy->hashes($table, $columns));
                foreach ($now + $noted as $key => $_) {
                    $judge($key, $noted[$key] ?? null, $now[$key] ?? null, $live[$key] ?? null);
                }
                return $out;
            }
            // All three in the order of their numbers: none has to fit into the memory.
            $three = [$this->noted($table), $this->copy->hashes($table, $columns), $this->live->hashes($table, $columns)];
            while (true) {
                $key = null;
                foreach ($three as $one) {
                    if ($one->valid() && ($key === null || (int) $one->key() < $key)) {
                        $key = (int) $one->key();
                    }
                }
                if ($key === null) {
                    return $out;
                }
                $is = [null, null, null];
                foreach ($three as $i => $one) {
                    if ($one->valid() && (int) $one->key() === $key) {
                        $is[$i] = $one->current();
                        $one->next();
                    }
                }
                $judge($key, ...$is);
            }
        }

        private function compareTable(string $table): void
        {
            $changed = $this->same($table, $this->changedRows($table));
            if ($changed === []) {
                return;
            }
            switch ($table) {
                case 'posts':
                case 'postmeta':
                case 'term_relationships':
                    $changed = $this->ofPosts($table, $changed);
                    break;
                case 'terms':
                case 'term_taxonomy':
                case 'termmeta':
                    $changed = array_map(static function (array $c): array { return array_merge($c, ['terms', 'terms', '']); }, $changed);
                    break;
                default:
                    $changed = array_map(static function (array $c) use ($table): array { return array_merge($c, ["table:$table", 'table', '']); }, $changed);
            }
            foreach ($changed as [$key, $state, $live, $id, $kind, $type]) {
                $unit = &$this->unit($id, $kind);
                $unit['live_changed'] = $unit['live_changed'] || $live;
                $unit['clash'] = $unit['clash'] || isset($this->clashes["$table $key"]);
                // A page is new or gone if its own row is, and not if something at it is.
                if (strpos($id, 'post:') === 0) {
                    $own = $table === 'posts' && $id === "post:$key";
                    $unit['state'] = $own ? $state : ($unit['state'] ?: 'changed');
                    $unit['type'] = $type ?: $unit['type'];
                } else {
                    $unit['state'] = self::joined($unit['state'], $state);
                    $unit['count'] += $kind === 'pictures' ? 0 : 1;
                }
                unset($unit);
                $this->rows[$table][] = [$key, $state, $id];
            }
        }

        /**
         * Leaves out what the live site has just so already, as after it was brought
         * there. And it finds what has the number of something else there: then the live
         * site has got more than we left numbers for, and what is new in the copy would
         * take the place of an order.
         */
        private function same(string $table, array $changed): array
        {
            $ask = [];
            foreach ($changed as $i => [$key, $state, $live]) {
                if ($state !== 'removed' && $live) {
                    $ask[$key] = $i;
                }
            }
            $compared = array_flip($this->copy->shape($table)['compared']);
            foreach (array_chunk(array_keys($ask), 200) as $keys) {
                $keys = array_map('strval', $keys);
                $here = iterator_to_array($this->live->rows($table, $keys));
                foreach ($this->copy->rows($table, $keys) as $key => $row) {
                    if (!isset($here[$key])) {
                        continue;
                    }
                    $row = $this->changed($row);
                    if (array_intersect_key($row, $compared) == array_intersect_key($here[$key], $compared)) {
                        unset($changed[$ask[$key]]);
                    } elseif ($changed[$ask[$key]][1] === 'added' && $this->copy->shape($table)['number']) {
                        $self = array_flip(self::SELF[$table] ?? []);
                        if ($self === [] || array_intersect_key($row, $self) != array_intersect_key($here[$key], $self)) {
                            $this->clashes["$table $key"] = true;
                        }
                    }
                }
            }
            return array_values($changed);
        }

        /** A row of the copy, as the live site has to have it. */
        private function changed(array $row): array
        {
            foreach ($row as $column => $value) {
                // Also the name by which feeds know a page: that of a new one has the copy's address.
                if ($value !== null) {
                    $row[$column] = innkeeper_change((string) $value, $this->changes);
                }
            }
            return $row;
        }

        /** Says to which page, product, menu or picture each row belongs. */
        private function ofPosts(string $table, array $changed): array
        {
            $post = [];
            $keep = [];
            $gone = [];
            foreach ($changed as [$key, $state]) {
                $gone[$state === 'removed' ? 'live' : 'copy'][] = $key;
            }
            foreach ($gone as $where => $keys) {
                $site = $where === 'live' ? $this->live : $this->copy;
                if ($table === 'posts') {
                    $keep += array_fill_keys($keys, true);
                    $post += array_combine($keys, $keys);
                    continue;
                }
                $column = $table === 'postmeta' ? 'post_id' : 'object_id';
                foreach ($site->rows($table, $keys, $table === 'postmeta' ? ['post_id', 'meta_key'] : []) as $key => $row) {
                    $post[$key] = (string) $row[$column];
                    $keep[$key] = $table !== 'postmeta' || !in_array($row['meta_key'], self::NO_META, true) ? true : 'new';
                }
            }
            $about = $this->aboutPosts(array_values(array_unique($post)));
            $out = [];
            foreach ($changed as $c) {
                $id = $post[$c[0]] ?? null;
                if ($id === null || !isset($about[$id])) {
                    continue;
                }
                [$type, $status, $parent, $known] = $about[$id];
                if (in_array($type, self::NO_POSTS, true) || $status === 'auto-draft' || ($keep[$c[0]] === 'new' && $known)) {
                    continue;
                }
                if (in_array($type, self::LOOK_POSTS, true)) {
                    $out[] = array_merge($c, ['look', 'look', '']);
                } elseif ($type === 'attachment') {
                    if ($c[1] === 'removed') {
                        continue;
                    }
                    $out[] = array_merge($c, ['pictures', 'pictures', '']);
                } elseif ($type === 'product_variation') {
                    $out[] = array_merge($c, ["post:$parent", 'post', 'product']);
                } else {
                    $out[] = array_merge($c, ["post:$id", 'post', $type]);
                }
            }
            return $out;
        }

        private array $posts = [];

        /** What some posts are: [type, status, parent, whether the live site has it]. */
        private function aboutPosts(array $ids): array
        {
            $ids = array_values(array_filter($ids, function ($id): bool { return !array_key_exists($id, $this->posts); }));
            foreach ([[$this->live, true], [$this->copy, false]] as [$site, $live]) {
                foreach ($site->rows('posts', $ids, ['post_type', 'post_status', 'post_parent', 'post_title']) as $id => $row) {
                    $this->posts[$id] = [$row['post_type'], $row['post_status'], $row['post_parent'], $live || ($this->posts[$id][3] ?? false), $row['post_title']];
                }
            }
            return $this->posts;
        }

        private function compareOptions(): void
        {
            $noted = $this->notedOptions();
            $now = $this->copy->options();
            $live = $this->live->options();
            $payments = [];
            foreach (require __DIR__ . '/payments.php' as [, , $options]) {
                $payments += $options;
            }
            $theme = 'theme_mods_' . $this->copy->option('stylesheet');
            foreach ($now + $noted as $name => $_) {
                $name = (string) $name;
                if (strpos($name, 'theme_mods_') === 0 && $name !== $theme) {
                    continue; // of a theme that is not on
                }
                $value = $now[$name] ?? null;
                $then = $noted[$name] ?? null;
                if ($then === null ? $value === null : ($value !== null && md5($value) === $then[1])) {
                    continue;
                }
                if ($value === null) {
                    continue; // an option that is gone is as good as its default, which nobody can tell from here
                }
                $value = $this->ownPayments(innkeeper_change($value, $this->changes), $live[$name] ?? null, $payments[$name] ?? null);
                if ($value === null || $value === ($live[$name] ?? null)) {
                    continue;
                }
                [$id, $kind] = preg_match(self::LOOK, $name) ? ['look', 'look'] : ['settings', 'settings'];
                $unit = &$this->unit($id, $kind);
                $unit['count']++;
                $unit['names'][] = $name;
                $unit['state'] = 'changed';
                $unit['live_changed'] = $unit['live_changed'] || (isset($live[$name]) ? md5($live[$name]) : null) !== ($then[0] ?? null);
                unset($unit);
                $this->rows['options'][] = [$name, $value, $id];
            }
        }

        /** The live site keeps its own mode of payment; null if there is nothing else. */
        private function ownPayments(string $value, ?string $live, $setting): ?string
        {
            if ($setting === null) {
                return $value;
            }
            if (is_string($setting)) {
                return null;
            }
            $new = @unserialize($value, ['allowed_classes' => false]);
            $old = $live === null ? [] : @unserialize($live, ['allowed_classes' => false]);
            if (!is_array($new)) {
                return null;
            }
            unset($new[$setting[0]]);
            if (is_array($old) && array_key_exists($setting[0], $old)) {
                $new[$setting[0]] = $old[$setting[0]];
            }
            // In the order that the live site has, so that the same is the same.
            return serialize(is_array($old) ? array_replace(array_intersect_key($old, $new), $new) : $new);
        }

        private function nameThem(string $live, string $copy): void
        {
            foreach ($this->units as $id => &$unit) {
                $name = explode(':', $id, 2)[1] ?? '';
                switch ($unit['kind']) {
                    case 'core':
                        $unit['title'] = 'WordPress';
                        $unit['from'] = self::coreVersion($live);
                        $unit['to'] = self::coreVersion($copy);
                        break;
                    case 'plugin':
                    case 'theme':
                        [$title, $unit['to']] = self::header($copy, $unit['kind'], $name);
                        [$old, $unit['from']] = self::header($live, $unit['kind'], $name);
                        $unit['title'] = $title ?: $old ?: $name;
                        if ($unit['files'] !== []) {
                            $unit['state'] = !file_exists(self::place($copy, $unit['kind'], $name)) ? 'removed' : (file_exists(self::place($live, $unit['kind'], $name)) ? 'changed' : 'added');
                        }
                        break;
                    case 'post':
                        $unit['title'] = html_entity_decode(strip_tags((string) ($this->posts[$name][4] ?? '')), ENT_QUOTES | ENT_HTML5, 'UTF-8');
                        $unit['type'] = $unit['type'] ?: (string) ($this->posts[$name][0] ?? '');
                        $unit['state'] = !($this->posts[$name][3] ?? false) ? 'added' : ($unit['state'] === 'added' ? 'changed' : $unit['state']);
                        break;
                    case 'files':
                    case 'table':
                        $unit['title'] = $name;
                        break;
                }
            }
            unset($unit);
        }

        private static function place(string $root, string $kind, string $name): string
        {
            $base = "$root/wp-content/" . ($kind === 'plugin' ? 'plugins' : 'themes') . "/$name";
            return $kind === 'plugin' && is_file("$base.php") ? "$base.php" : $base;
        }

        private static function coreVersion(string $root): string
        {
            $text = (string) @file_get_contents("$root/wp-includes/version.php", false, null, 0, 4096);
            return preg_match('/\$wp_version\s*=\s*[\'"]([^\'"]+)/', $text, $m) ? $m[1] : '';
        }

        /** What a plugin or theme is called, and its version. */
        private static function header(string $root, string $kind, string $name): array
        {
            $place = self::place($root, $kind, $name);
            $files = $kind === 'theme' ? ["$place/style.css"] : (is_file($place) ? [$place] : (array) glob(addcslashes($place, '*?[]\\') . '/*.php'));
            foreach ($files as $file) {
                $text = (string) @file_get_contents($file, false, null, 0, 8192);
                if (preg_match('/^(?:[ \t]*<\?php)?[ \t\/*#@]*(?:Plugin|Theme) Name:(.*)$/mi', $text, $m)) {
                    $clean = static function (string $s): string { return trim(strip_tags((string) preg_replace('/\s*(?:\*\/|\?>).*/', '', $s))); };
                    return [$clean($m[1]), preg_match('/^[ \t\/*#@]*Version:(.*)$/mi', $text, $v) ? $clean($v[1]) : ''];
                }
            }
            return ['', ''];
        }

        /** What there is, for the panel. */
        public function told(int $made): array
        {
            $order = array_flip(['core', 'theme', 'plugin', 'look', 'post', 'terms', 'pictures', 'translations', 'files', 'settings', 'table']);
            $units = array_values($this->units);
            usort($units, static function (array $a, array $b) use ($order): int {
                return [$order[$a['kind']], strtolower($a['title'])] <=> [$order[$b['kind']], strtolower($b['title'])];
            });
            $out = [];
            foreach (array_slice($units, 0, self::MOST) as $u) {
                $u['names'] = array_slice($u['kind'] === 'settings' || $u['kind'] === 'look' ? $u['names'] : array_column($u['files'], 0), 0, 30);
                unset($u['files'], $u['clash']);
                $out[] = $u;
            }
            return ['units' => $out, 'skipped' => $this->skipped, 'more' => max(count($units) - self::MOST, 0), 'since' => $this->since($made)];
        }

        /** What the live site has got since the copy was made. */
        private function since(int $made): array
        {
            $at = gmdate('Y-m-d H:i:s', $made);
            $count = function (string $table, string $where) use ($at): int {
                if (!$this->live->has($table)) {
                    return 0;
                }
                return (int) $this->live->db->query('SELECT COUNT(*) FROM ' . $this->live->table($table) . ' WHERE ' . str_replace(':at', "'$at'", $where))->fetch_row()[0];
            };
            return [
                'orders' => max(
                    $count('wc_orders', "date_created_gmt > :at AND type = 'shop_order' AND status NOT IN ('auto-draft', 'trash', 'wc-checkout-draft')"),
                    $count('posts', "post_date_gmt > :at AND post_type IN ('shop_order', 'edd_payment', 'give_payment') AND post_status NOT IN ('auto-draft', 'trash', 'wc-checkout-draft')")
                ),
                'comments' => $count('comments', "comment_date_gmt > :at AND comment_approved IN ('0', '1') AND comment_type IN ('', 'comment', 'review', 'pingback', 'trackback')"),
                'people' => $count('users', 'user_registered > :at'),
                'posts' => $count('posts', "post_modified_gmt > :at AND post_type IN ('post', 'page', 'product') AND post_status NOT IN ('auto-draft', 'trash', 'inherit')"),
            ];
        }

        /* To the live site. */

        /**
         * Looks whether what was chosen can be brought, and returns it without what the
         * live site has by now. What was changed there as well has to be named in $over.
         */
        public function check(array $chosen, array $over, string $live): array
        {
            $chosen = array_values(array_filter($chosen, function (string $id): bool { return isset($this->units[$id]); }));
            if ($chosen === []) {
                throw new RuntimeException('There is nothing to bring: the live site has all of it already.');
            }
            foreach ($chosen as $id) {
                $title = $this->units[$id]['title'] ?: $id;
                if ($this->units[$id]['clash']) {
                    throw new RuntimeException("The live site has got so much since the copy was made that both have given the same number to different things: $title. Make a new copy, and do it again there.");
                }
                if ($this->units[$id]['live_changed'] && !in_array($id, $over, true)) {
                    throw new RuntimeException("Meanwhile, somebody has changed this on the live site, too: $title. Look again at what was changed.");
                }
            }
            $this->writable($chosen, $live);
            return $chosen;
        }

        /**
         * Brings what was checked. Visitors read meanwhile that the site is back in a
         * moment: that is WordPress's own way, and ends by itself after ten minutes.
         *
         * @return string[] what is to be turned on or off afterwards, such as "plugin on shop/shop.php"
         */
        public function apply(array $chosen, string $live, string $copy, string $keep): array
        {
            file_put_contents("$live/.maintenance", '<?php $upgrading = ' . time() . ';');
            foreach ($chosen as $id) {
                $this->bringFiles($this->units[$id], $live, $copy, $keep);
            }
            $this->bringRows($chosen);
            $then = in_array('core', $chosen, true) ? ['core new WordPress'] : [];
            foreach ($chosen as $id) {
                $unit = $this->units[$id];
                if ($unit['active'] === '' || $unit['state'] === 'removed') {
                    continue;
                }
                if ($unit['kind'] === 'theme') {
                    $then[] = 'theme on ' . substr($id, strlen('theme:'));
                    continue;
                }
                foreach ($unit['names'] as $file) {
                    $then[] = "plugin $unit[active] $file";
                }
            }
            return $then;
        }

        /** Looks before anything is changed whether the tables of both fit together. */
        private function writable(array $chosen, string $live): void
        {
            foreach ($this->rows as $table => $rows) {
                if ($table === 'options' || array_intersect(array_column($rows, 2), $chosen) === [] || !$this->live->has($table)) {
                    continue;
                }
                $missing = array_diff($this->copy->shape($table)['columns'], $this->live->shape($table)['columns']);
                if ($missing !== []) {
                    throw new RuntimeException("The table $table has another form in the copy, since an update there. Bring the plugin that it belongs to first, and open the live site's administration once.");
                }
            }
            if (!is_writable("$live/wp-content")) {
                throw new RuntimeException('The folder wp-content of the live site cannot be written.');
            }
        }

        private function bringFiles(array $unit, string $live, string $copy, string $keep): void
        {
            if ($unit['files'] === []) {
                return;
            }
            $name = explode(':', $unit['id'], 2)[1] ?? '';
            if ($unit['kind'] === 'plugin' || $unit['kind'] === 'theme') {
                $from = self::place($copy, $unit['kind'], $name);
                $to = self::place($live, $unit['kind'], $name);
                $this->exchange(file_exists($from) ? $from : null, file_exists($from) ? $live . substr($from, strlen($copy)) : $to, $live);
                return;
            }
            if ($unit['kind'] === 'core') {
                foreach (['wp-admin', 'wp-includes'] as $folder) {
                    $this->exchange("$copy/$folder", "$live/$folder", $live);
                }
            }
            foreach ($unit['files'] as [$path, $state]) {
                if ($unit['kind'] === 'core' && strpos($path, '/') !== false) {
                    continue;
                }
                $to = "$live/$path";
                if ($unit['kind'] === 'pictures' && is_file($to)) {
                    // The kept state of the live site has no pictures: these are put to it.
                    self::folder(dirname("$keep/$path"));
                    self::copyFile($to, "$keep/$path");
                }
                if ($state === 'removed') {
                    if (is_file($to)) {
                        unlink($to);
                    }
                    continue;
                }
                self::folder(dirname($to));
                self::copyFile("$copy/$path", "$to.innkeeper-new");
                if (!rename("$to.innkeeper-new", $to)) {
                    throw new RuntimeException("$path cannot be written.");
                }
            }
        }

        /** Puts a copy of a folder, or nothing, in the place of another one, in one step. */
        private function exchange(?string $from, string $to, string $live): void
        {
            $beside = "$live/wp-content/upgrade/innkeeper-" . bin2hex(random_bytes(6));
            self::folder($beside);
            if ($from !== null) {
                self::copyTree($from, "$beside/new");
            }
            if (file_exists($to) && !rename($to, "$beside/old")) {
                throw new RuntimeException('The live site\'s files cannot be replaced: ' . basename($to) . '.');
            }
            if ($from !== null && !rename("$beside/new", $to)) {
                rename("$beside/old", $to);
                throw new RuntimeException('The live site\'s files cannot be replaced: ' . basename($to) . '.');
            }
            self::remove($beside);
        }

        private static function folder(string $folder): void
        {
            if (!is_dir($folder) && !mkdir($folder, 0777, true) && !is_dir($folder)) {
                throw new RuntimeException("The folder $folder cannot be made.");
            }
        }

        private static function copyFile(string $from, string $to): void
        {
            if (!copy($from, $to)) {
                throw new RuntimeException(basename($from) . ' cannot be copied.');
            }
            // As it was, so that it can be told later that both are the same.
            chmod($to, fileperms($from) & 0777);
            touch($to, (int) filemtime($from));
        }

        private static function copyTree(string $from, string $to): void
        {
            if (is_file($from)) {
                self::copyFile($from, $to);
                return;
            }
            self::folder($to);
            foreach (array_diff((array) scandir($from), ['.', '..']) as $name) {
                if (!is_link("$from/$name")) { // plugins have none, and one can lead anywhere
                    self::copyTree("$from/$name", "$to/$name");
                }
            }
        }

        private static function remove(string $path): void
        {
            if (is_dir($path) && !is_link($path)) {
                foreach (array_diff((array) scandir($path), ['.', '..']) as $name) {
                    self::remove("$path/$name");
                }
                rmdir($path);
            } else {
                unlink($path);
            }
        }

        private function bringRows(array $chosen): void
        {
            $posts = (bool) array_filter($chosen, static function (string $id): bool { return strpos($id, 'post:') === 0 || $id === 'look'; });
            $db = $this->live->db;
            $db->query('SET foreign_key_checks = 0');
            // A new table of a plugin's first: making one ends a transaction.
            foreach ($this->rows as $table => $rows) {
                if ($table !== 'options' && !$this->live->has($table) && array_intersect(array_column($rows, 2), $chosen) !== []) {
                    $db->query($this->copy->db->query('SHOW CREATE TABLE ' . $this->copy->table($table))->fetch_row()[1]);
                }
            }
            $author = $db->query('SELECT MIN(user_id) FROM ' . $this->live->table('usermeta') . " WHERE meta_key = '" . $db->real_escape_string($this->live->prefix)
                . "capabilities' AND meta_value LIKE '%\"administrator\"%'")->fetch_row()[0];
            $touched = [];
            $db->begin_transaction();
            foreach ($this->rows as $table => $rows) {
                if ($table === 'options') {
                    $this->bringOptions(array_filter($rows, static function (array $r) use ($chosen): bool { return in_array($r[2], $chosen, true); }));
                    continue;
                }
                $put = $drop = [];
                foreach ($rows as [$key, $state, $id]) {
                    // Pages and menus need their new categories.
                    if (in_array($id, $chosen, true) || ($posts && $id === 'terms' && $state === 'added')) {
                        if ($state === 'removed') {
                            $drop[] = $key;
                        } else {
                            $put[] = $key;
                        }
                        if ($table === 'posts') {
                            $touched[] = (int) $key;
                        }
                    }
                }
                foreach (array_chunk($drop, 200) as $some) {
                    $db->query('DELETE FROM ' . $this->live->table($table) . ' WHERE ' . $this->live->where($table, $some));
                }
                $mine = $table === 'posts' ? ['comment_count', 'post_author'] : ($table === 'term_taxonomy' ? ['count'] : []);
                foreach (array_chunk($put, 200) as $some) {
                    $here = $mine === [] ? [] : iterator_to_array($this->live->rows($table, $some, $mine));
                    foreach ($this->copy->rows($table, $some) as $key => $row) {
                        $row = $this->changed($row);
                        if ($table === 'posts') {
                            $row['comment_count'] = $here[$key]['comment_count'] ?? '0';
                            $row['post_author'] = $here[$key]['post_author'] ?? $this->known($row['post_author'], (string) $author);
                        } elseif ($table === 'term_taxonomy') {
                            $row['count'] = $here[$key]['count'] ?? '0';
                        }
                        $this->live->put($table, $row);
                    }
                }
            }
            // Yoast SEO has its own notes on each page, which it makes anew.
            if ($touched !== [] && $this->live->has('yoast_indexable')) {
                $db->query('DELETE FROM ' . $this->live->table('yoast_indexable') . " WHERE object_type = 'post' AND object_id IN (" . implode(', ', $touched) . ')');
            }
            $db->commit();
        }

        private array $people = [];

        /** Somebody who has an account on the live site: the writer if they have, or an administrator. */
        private function known(string $writer, string $else): string
        {
            if (!isset($this->people[$writer])) {
                $this->people[$writer] = $this->live->db->query('SELECT 1 FROM ' . $this->live->table('users') . ' WHERE ID = ' . (int) $writer)->num_rows === 1;
            }
            return $this->people[$writer] ? $writer : ($else ?: $writer);
        }

        private function bringOptions(array $rows): void
        {
            $db = $this->live->db;
            $table = $this->live->table('options');
            foreach ($rows as [$name, $value]) {
                $from = $this->copy->db->query('SELECT autoload FROM ' . $this->copy->table('options') . " WHERE option_name = '" . $this->copy->db->real_escape_string($name) . "'")->fetch_row();
                $db->query("INSERT INTO $table (option_name, option_value, autoload) VALUES ('" . $db->real_escape_string($name) . "', '" . $db->real_escape_string($value) . "', '"
                    . $db->real_escape_string($from[0] ?? 'yes') . "') ON DUPLICATE KEY UPDATE option_value = VALUES(option_value)");
            }
        }
    }
}

// Only when WP-CLI runs it: the tests take the classes.
if (defined('WP_CLI') && isset($GLOBALS['wpdb']) && getenv('IK_DO') !== false) {
    (static function (): void {
        mysqli_report(MYSQLI_REPORT_ERROR | MYSQLI_REPORT_STRICT);
        $facts = (string) getenv('IK_FACTS');
        $prefix = $GLOBALS['wpdb']->base_prefix;
        $here = new Innkeeper_Site_Rows([DB_HOST, DB_USER, DB_PASSWORD, DB_NAME], $prefix);
        $changes = new Innkeeper_Changes($facts, $here);
        $do = getenv('IK_DO');
        if ($do === 'before' || $do === 'after') {
            $changes->$do();
            return;
        }
        try {
            [$live, $copy] = [(string) getenv('IK_LIVE'), (string) getenv('IK_COPY')];
            $is = json_decode((string) getenv('IK_COPY_IS'), true);
            $there = new Innkeeper_Site_Rows(array_slice((array) $is, 0, 4), $prefix);
            $host = static function (string $url): string { return explode('/', explode('://', $url, 2)[1] ?? '', 2)[0]; };
            $back = innkeeper_changes([$host((string) $is[4])], $host((string) $here->option('home')), $copy, $live);
            $changes->compare($there, $live, $copy, $back, (string) getenv('IK_LISTS'));
            if ($do === 'compare') {
                file_put_contents((string) getenv('IK_OUT'), (string) json_encode($changes->told((int) file_get_contents("$facts/made")), JSON_INVALID_UTF8_SUBSTITUTE | JSON_PARTIAL_OUTPUT_ON_ERROR));
                return;
            }
            $list = static function (string $name): array { return preg_split('/\n/', (string) getenv($name), -1, PREG_SPLIT_NO_EMPTY); };
            $chosen = $changes->check($list('IK_UNITS'), $list('IK_OVER'), $live);
            if ($do === 'check') {
                return;
            }
            $then = $changes->apply($chosen, $live, $copy, (string) getenv('IK_KEEP'));
            file_put_contents((string) getenv('IK_OUT'), implode("\n", $then) . "\n");
        } catch (RuntimeException $e) {
            WP_CLI::error($e->getMessage());
        }
    })();
}
