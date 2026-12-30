// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// words are for texts that compress about as well as those of people do.
var words = strings.Fields("the order of a shop is made by somebody who waits for an answer and does not know that the server changes under it while they look at blue shoes size forty two with free shipping to every place in town where it rains on monday")

// upTo is a number below n. Nothing here is a secret.
func upTo(n int) int { return rand.IntN(n) } //nolint:gosec // made up

func text(n int) string {
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(words[upTo(len(words))])
		b.WriteByte(' ')
		if upTo(6) == 0 {
			fmt.Fprintf(&b, "%x ", upTo(1<<32))
		}
	}
	return b.String()[:n]
}

// fill makes a shop of about so many megabytes: as in WordPress, most of it is
// in the table with the details of posts, and next in the posts.
func fill(ctx context.Context, e engine, d *sql.DB, megabytes int) error {
	for _, q := range e.tables() {
		if _, err := d.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("%s: %w", q, err)
		}
	}
	type part struct {
		table, columns string
		rows           int
		row            func(i int) []any
	}
	mb := megabytes << 20
	parts := []part{
		{"posts", "title, content, status", mb * 25 / 100 / 2600, func(int) []any { return []any{text(40), text(2400), "publish"} }},
		{"postmeta", "post_id, meta_key, meta_value", mb * 60 / 100 / 230, func(int) []any { return []any{upTo(5000) + 1, "_key_" + words[upTo(40)], text(120)} }},
		{"options", "name, value", 600, func(i int) []any { return []any{fmt.Sprintf("option_%d", i), text(900)} }},
		{"sessions", "name, value", max(200, mb*15/100/2100), func(i int) []any { return []any{fmt.Sprintf("session_%d", i), text(1800)} }},
		{"visits", "what", 3000, func(int) []any { return []any{text(60)} }},
	}
	for _, p := range parts {
		n := strings.Count(p.columns, ",") + 1
		each := min(500, max(1, p.rows))
		var wg sync.WaitGroup
		errs := make(chan error, 4)
		var next atomic.Int64
		for range 4 {
			wg.Go(func() {
				for {
					from := int(next.Add(int64(each))) - each
					if from >= p.rows {
						return
					}
					count := min(each, p.rows-from)
					args := make([]any, 0, count*n)
					for i := range count {
						args = append(args, p.row(from+i)...)
					}
					if _, err := d.ExecContext(ctx, e.insert(p.table, p.columns, n, count), args...); err != nil {
						errs <- err
						return
					}
				}
			})
		}
		wg.Wait()
		select {
		case err := <-errs:
			return fmt.Errorf("%s: %w", p.table, err)
		default:
		}
	}
	return nil
}

// gate stands for the edge: it holds whoever comes while the project changes
// its server, and then sends them to the new one.
type gate struct {
	mu sync.RWMutex // held for writing while nobody may pass
	to *sql.DB
}

// customers order without a break, so many times a second in all, until stop
// is closed. Each order has a number of its own, and whoever got an answer
// remembers it.
type customers struct {
	e       engine
	g       *gate
	mu      sync.Mutex
	done    []string
	failed  []string
	longest time.Duration
	stop    chan struct{}
	wg      sync.WaitGroup
}

func order(ctx context.Context, e engine, g *gate, perSecond int, quiet bool) *customers {
	c := &customers{e: e, g: g, stop: make(chan struct{})}
	const people = 25
	for p := range people {
		c.wg.Go(func() {
			tick := time.NewTicker(time.Second * people / time.Duration(perSecond))
			defer tick.Stop()
			for i := 0; ; i++ {
				select {
				case <-c.stop:
					return
				case <-tick.C:
				}
				no := fmt.Sprintf("%d-%d", p, i)
				began := time.Now()
				g.mu.RLock()
				do := buy
				if quiet {
					do = visit
				}
				err := do(ctx, e, g.to, no)
				g.mu.RUnlock()
				c.mu.Lock()
				c.longest = max(c.longest, time.Since(began))
				if err != nil {
					c.failed = append(c.failed, no+": "+err.Error())
				} else {
					c.done = append(c.done, no)
				}
				c.mu.Unlock()
			}
		})
	}
	return c
}

func (c *customers) end() {
	close(c.stop)
	c.wg.Wait()
}

// buy is one order: a post with its details, the session, the stock, a counter
// and a line in a table without a key, as some plugins have one.
func buy(ctx context.Context, e engine, d *sql.DB, no string) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	id, err := e.insertPost(ctx, tx, no)
	if err != nil {
		return err
	}
	var args []any
	for range 12 {
		args = append(args, id, "_order_detail", text(60))
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{e.insert("postmeta", "post_id, meta_key, meta_value", 3, 12), args},
		{e.bind("UPDATE sessions SET value = ? WHERE name = ?"), []any{text(1800), fmt.Sprintf("session_%d", upTo(200))}},
		{e.bind("UPDATE options SET value = ? WHERE name = ?"), []any{no, fmt.Sprintf("option_%d", upTo(600))}},
		{e.insert("visits", "what", 1, 1), []any{no}},
	} {
		if _, err := tx.ExecContext(ctx, q.sql, q.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// visit is somebody who only looks. A site writes then, too.
func visit(ctx context.Context, e engine, d *sql.DB, no string) error {
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{e.bind("UPDATE sessions SET value = ? WHERE name = ?"), []any{text(1800), fmt.Sprintf("session_%d", upTo(200))}},
		{e.bind("UPDATE options SET value = ? WHERE name = ?"), []any{no, fmt.Sprintf("option_%d", upTo(600))}},
		{e.insert("visits", "what", 1, 1), []any{no}},
	} {
		if _, err := d.ExecContext(ctx, q.sql, q.args...); err != nil {
			return err
		}
	}
	return nil
}

// lost says which orders that were answered are not there, or are there more
// than once.
func (c *customers) lost(ctx context.Context, d *sql.DB) (missing, twice int, err error) {
	rows, err := d.QueryContext(ctx, "SELECT what, count(*) FROM visits GROUP BY what")
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = rows.Close() }()
	have := map[string]int{}
	for rows.Next() {
		var no string
		var n int
		if err := rows.Scan(&no, &n); err != nil {
			return 0, 0, err
		}
		have[no] = n
	}
	for _, no := range c.done {
		switch n := have[no]; {
		case n == 0:
			missing++
		case n > 1:
			twice++
		}
	}
	return missing, twice, rows.Err()
}

var allTables = []string{"options", "postmeta", "posts", "sessions", "visits"}
