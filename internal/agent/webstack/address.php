<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0087); changes here are overwritten.
//
// Changes the address, and the folder, that a WordPress has in its content:
//
//	wp --skip-plugins --skip-themes eval-file address.php
//
// The environment says from what to what: IK_HOST_FROM (one or more, with a
// space between them) and IK_HOST_TO; IK_FOLDER_FROM and IK_FOLDER_TO. IK_TABLES
// names some tables, if not all of the site's are meant. PHP 7.4 must run this.
//
// WP-CLI's own search-replace either reads every row, which takes minutes in a
// shop of some size, or cannot tell example.com from example.com.au. And it
// leaves out what plugins keep as objects, as it has no class for them. This
// one never makes an object of anything: it only changes the texts, and the
// lengths that stand before them.

if (!function_exists('innkeeper_changes')) {
    /**
     * What is to change, as [pattern, function that makes the new text].
     *
     * @param string[] $hosts
     */
    function innkeeper_changes(array $hosts, string $host, string $folder, string $newFolder): array
    {
        $changes = [];
        foreach ($hosts as $old) {
            // Not what only starts alike: example.com is not in example.com.au.
            $end = preg_quote($old, '#') . '(?!\.?[a-z0-9-]|:[0-9])';
            // Also as its editor and page builders keep them, in JSON: https:\/\/.
            $changes[] = ['#(?:(https?:)|(?<![:\\\\/a-z0-9]))(\\\\*/\\\\*/)' . $end . '#i', static function (array $m) use ($host): string {
                return ($m[1] === '' ? '' : 'https:') . $m[2] . $host;
            }];
            // And in the address of something that gets it along.
            $changes[] = ['#https?(%3A%2F%2F)' . $end . '#i', static function (array $m) use ($host): string {
                return 'https' . $m[1] . $host;
            }];
        }
        if ($folder !== '') {
            $parts = array_map(static function (string $p): string { return preg_quote($p, '#'); }, explode('/', trim($folder, '/')));
            $changes[] = ['#(?<![a-z0-9._-])(\\\\*/)' . implode('\1', $parts) . '(?![a-z0-9._-])#i', static function (array $m) use ($newFolder): string {
                return $m[1] . implode($m[1], explode('/', trim($newFolder, '/')));
            }];
        }
        return $changes;
    }

    /** A plain text, changed. */
    function innkeeper_change_text(string $text, array $changes): string
    {
        foreach ($changes as [$pattern, $make]) {
            $new = preg_replace_callback($pattern, $make, $text);
            $text = $new ?? $text; // null for a text that the pattern cannot be tried on
        }
        return $text;
    }

    /** A value of the database, changed: a text, or what PHP's serialize() made. */
    function innkeeper_change(string $value, array $changes): string
    {
        if (strlen($value) > 3 && preg_match('/^(?:[aObids]:|[CEN][:;])/', $value)) {
            $at = 0;
            $new = innkeeper_serialized($value, $at, $changes, 0);
            if ($new !== null && $at === strlen($value)) {
                return $new;
            }
        }
        return innkeeper_change_text($value, $changes);
    }

    /** One serialized value that starts at $at, changed; null if it is none. */
    function innkeeper_serialized(string $s, int &$at, array $changes, int $depth): ?string
    {
        if ($depth > 200) {
            return null;
        }
        switch ($s[$at] ?? '') {
            case 'N':
                return substr($s, $at, 2) === 'N;' ? innkeeper_take($s, $at, 2) : null;
            case 'b':
            case 'i':
            case 'd':
            case 'r':
            case 'R':
                return preg_match('/\G[bidrR]:[^;"{}]+;/', $s, $m, 0, $at) ? innkeeper_take($s, $at, strlen($m[0])) : null;
            case 's':
                $text = innkeeper_string($s, $at, 's', '";');
                if ($text === null) {
                    return null;
                }
                // It may have another serialized value in it.
                $text = innkeeper_change($text, $changes);
                return 's:' . strlen($text) . ':"' . $text . '";';
            case 'E':
            case 'S':
                return preg_match('/\G[ES]:\d+:"[^"]*";/', $s, $m, 0, $at) ? innkeeper_take($s, $at, strlen($m[0])) : null;
            case 'a':
                if (!preg_match('/\Ga:(\d+):\{/', $s, $m, 0, $at)) {
                    return null;
                }
                break;
            case 'O':
                if (!preg_match('/\GO:\d+:"[^"]*":(\d+):\{/', $s, $m, 0, $at)) {
                    return null;
                }
                break;
            case 'C':
                // Its own class wrote it, and only that can read it: it stays as it is.
                if (!preg_match('/\GC:\d+:"[^"]*":(\d+):\{/', $s, $m, 0, $at)) {
                    return null;
                }
                $length = strlen($m[0]) + (int) $m[1] + 1;
                return ($s[$at + $length - 1] ?? '') === '}' ? innkeeper_take($s, $at, $length) : null;
            default:
                return null;
        }
        $out = [innkeeper_take($s, $at, strlen($m[0]))];
        for ($n = 2 * (int) $m[1]; $n > 0; $n--) {
            // Names stay as they are, in arrays as in objects, unless they are addresses.
            $part = innkeeper_serialized($s, $at, $changes, $depth + 1);
            if ($part === null) {
                return null;
            }
            $out[] = $part;
        }
        if (($s[$at] ?? '') !== '}') {
            return null;
        }
        $at++;
        $out[] = '}';
        return implode('', $out);
    }

    function innkeeper_take(string $s, int &$at, int $length): string
    {
        $part = substr($s, $at, $length);
        $at += $length;
        return $part;
    }

    /** The text of s:<length>:"<text>"; at $at, which moves behind it. */
    function innkeeper_string(string $s, int &$at, string $kind, string $end): ?string
    {
        if (!preg_match('/\G' . $kind . ':(\d+):"/', $s, $m, 0, $at)) {
            return null;
        }
        $from = $at + strlen($m[0]);
        $length = (int) $m[1];
        if (substr($s, $from + $length, strlen($end)) !== $end) {
            return null;
        }
        $at = $from + $length + strlen($end);
        return substr($s, $from, $length);
    }

    /** Changes all tables whose names are given; returns how many values. */
    function innkeeper_change_tables(mysqli $db, array $tables, array $changes, array $needles): int
    {
        $changed = 0;
        foreach ($tables as $table) {
            $name = '`' . str_replace('`', '``', $table) . '`';
            $keys = $texts = [];
            foreach ($db->query("SHOW COLUMNS FROM $name")->fetch_all(MYSQLI_ASSOC) as $c) {
                $column = '`' . str_replace('`', '``', $c['Field']) . '`';
                if ($c['Key'] === 'PRI') {
                    $keys[] = $column;
                }
                // What a feed knows a page by: it stays the same wherever the page goes.
                if ($c['Field'] !== 'guid' && preg_match('/char|text|json/i', $c['Type']) && stripos($c['Extra'], 'generated') === false) {
                    $texts[] = $column;
                }
            }
            foreach ($texts as $column) {
                $changed += innkeeper_change_column($db, $name, $keys, $column, $changes, $needles);
            }
        }
        return $changed;
    }

    /** Changes one column. Rows are read in the order of their keys, those alone that have what is looked for. */
    function innkeeper_change_column(mysqli $db, string $table, array $keys, string $column, array $changes, array $needles): int
    {
        $has = implode(' OR ', array_map(static function (string $n) use ($db, $column): string {
            return "$column LIKE '%" . $db->real_escape_string(addcslashes($n, '\\%_')) . "%'";
        }, $needles));
        // Without a key, by its value: all rows with the same one change alike.
        $by = $keys !== [] ? $keys : [$column];
        $list = implode(', ', $by);
        $same = implode(' AND ', array_map(static function (string $k): string { return "$k <=> ?"; }, $by));
        $write = $db->prepare("UPDATE $table SET $column = ? WHERE $same");
        $changed = 0;
        $last = null;
        do {
            // Few at a time: a page builder can keep megabytes in one row.
            $after = $last === null ? '' : ' AND (' . $list . ') > (' . implode(', ', array_map(static function ($v) use ($db): string {
                return $v === null ? 'NULL' : "'" . $db->real_escape_string($v) . "'";
            }, $last)) . ')';
            $distinct = $keys !== [] ? '' : 'DISTINCT ';
            $rows = $db->query("SELECT $distinct$list, $column FROM $table WHERE ($has)$after ORDER BY $list LIMIT 100")->fetch_all(MYSQLI_NUM);
            $db->begin_transaction();
            foreach ($rows as $row) {
                $value = (string) array_pop($row);
                $last = $row;
                $new = innkeeper_change($value, $changes);
                if ($new !== $value) {
                    $values = array_merge([$new], $row);
                    $write->bind_param(str_repeat('s', count($values)), ...$values);
                    $write->execute();
                    $changed++;
                }
            }
            $db->commit();
        } while (count($rows) === 100);
        $write->close();
        return $changed;
    }
}

// Only when WP-CLI runs it: the tests and other programs take the functions.
if (defined('WP_CLI') && isset($GLOBALS['wpdb']) && getenv('IK_HOST_TO') !== false) {
    (static function (): void {
        mysqli_report(MYSQLI_REPORT_ERROR | MYSQLI_REPORT_STRICT);
        $db = $GLOBALS['wpdb']->dbh;
        $hosts = preg_split('/ +/', (string) getenv('IK_HOST_FROM'), -1, PREG_SPLIT_NO_EMPTY);
        $folder = rtrim((string) getenv('IK_FOLDER_FROM'), '/');
        $changes = innkeeper_changes($hosts, (string) getenv('IK_HOST_TO'), $folder, (string) getenv('IK_FOLDER_TO'));
        $needles = $hosts;
        if ($folder !== '') {
            $needles[] = $folder;
            $needles[] = str_replace('/', '\\/', $folder);
        }
        $tables = preg_split('/ +/', (string) getenv('IK_TABLES'), -1, PREG_SPLIT_NO_EMPTY);
        if ($tables === []) {
            $prefix = $GLOBALS['wpdb']->base_prefix;
            $found = $db->query("SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE'"
                . ' AND BINARY LEFT(table_name, ' . strlen($prefix) . ") = '" . $db->real_escape_string($prefix) . "'");
            $tables = array_column($found->fetch_all(MYSQLI_NUM), 0);
        }
        $n = innkeeper_change_tables($db, $tables, $changes, $needles);
        wp_cache_flush();
        echo $n === 1 ? "Changed it in 1 place.\n" : "Changed it in $n places.\n";
    })();
}
