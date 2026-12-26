<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0039); changes here are overwritten.

/**
 * A database for each mailbox: an SQLite file with its settings and contacts. Which one,
 * the session says, or the plugin while somebody signs in. A mailbox that is made anew
 * under an old name has another ID, and so another file.
 */
class rcube_db_innkeeper extends rcube_db_sqlite
{
    /** The IDs of the project's mailboxes, by their addresses. */
    public static array $boxes = [];
    public static string $dir = '';
    /** Where the agent puts tickets from the panel. */
    public static string $tickets = '';
    /** Who is signing in. */
    public static string $address = '';

    #[\Override]
    protected function conn_create($dsn)
    {
        $address = strtolower((string) ($_SESSION['username'] ?? '') ?: self::$address);
        $id = self::$boxes[$address] ?? '';
        if (preg_match('/^[0-9a-f-]{36}$/', $id) !== 1) {
            $this->db_error = true;
            $this->db_error_msg = 'There is no such mailbox.';

            return null;
        }
        $file = self::$dir . '/' . $id . '.sqlite';

        return parent::conn_create(['phptype' => 'sqlite', 'database' => $file, 'mode' => '0600'] + (array) $dsn);
    }

    /**
     * Roundcube has SQLite write to a log beside the file. A backup of Innkeeper's reads the
     * file alone, and nobody but one mailbox's owner writes to it.
     */
    #[\Override]
    protected function conn_configure($dsn, $dbh)
    {
        parent::conn_configure($dsn, $dbh);
        $dbh->setAttribute(PDO::ATTR_STATEMENT_CLASS, [innkeeper_rows::class]);
        $dbh->query('PRAGMA journal_mode = DELETE');
    }
}

/**
 * The rows of an answer, all at once. Roundcube reads the first and keeps the rest open,
 * so that nobody could write to the file for as long as its page takes, such as while
 * somebody downloads an attachment.
 */
class innkeeper_rows extends PDOStatement
{
    private ?array $rows = null;

    #[\Override]
    public function fetch(int $mode = PDO::FETCH_DEFAULT, int $cursorOrientation = PDO::FETCH_ORI_NEXT, int $cursorOffset = 0): mixed
    {
        $this->rows ??= parent::fetchAll($mode);

        return array_shift($this->rows) ?? false;
    }
}
