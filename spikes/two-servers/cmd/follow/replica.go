// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// replica is MariaDB following by its own means: the new server signs in to
// the old one and gets its whole log, with the changes of all projects.
type replica struct{ maria }

func (r replica) follow(ctx context.Context, w *way) error {
	if err := r.maria.follow(ctx, w); err != nil { // the copy, and where its log begins
		return err
	}
	for _, q := range []string{
		fmt.Sprintf("CHANGE MASTER 'move' TO MASTER_HOST = '127.0.0.1', MASTER_PORT = %d, MASTER_USER = '%s', MASTER_PASSWORD = '%s', MASTER_LOG_FILE = '%s', MASTER_LOG_POS = %s, MASTER_CONNECT_RETRY = 1", w.aPort, mover, password, w.at[0], w.at[1]),
		"SET GLOBAL `move`.replicate_do_db = '" + shop + "'",
		"START SLAVE 'move'",
	} {
		if _, err := w.bRoot.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("%s: %w", strings.Fields(q)[0], err)
		}
	}
	return r.catchUp(ctx, w)
}

func (replica) catchUp(ctx context.Context, w *way) error {
	var file, pos string
	var a, b any
	if err := w.aRoot.QueryRowContext(ctx, "SHOW MASTER STATUS").Scan(&file, &pos, &a, &b); err != nil {
		return err
	}
	var events sql.NullInt64
	if err := w.bRoot.QueryRowContext(ctx, "SELECT MASTER_POS_WAIT(?, "+pos+", 300, 'move')", file).Scan(&events); err != nil {
		return err
	}
	if !events.Valid || events.Int64 < 0 {
		return errors.New("it stopped following")
	}
	return nil
}

func (replica) unfollow(ctx context.Context, w *way) error {
	_, err := w.bRoot.ExecContext(ctx, "STOP SLAVE 'move'; RESET SLAVE 'move' ALL")
	return err
}
