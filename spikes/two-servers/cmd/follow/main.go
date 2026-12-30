// SPDX-License-Identifier: AGPL-3.0-only

// Follow measures for how long the visitors of a shop have to wait while its
// database moves to another server, in three ways (see the README).
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/spikes/two-servers/line"
)

func main() {
	if err := work(); err != nil {
		fmt.Fprintln(os.Stderr, "follow:", err)
		os.Exit(1)
	}
}

func work() error {
	which := flag.String("engine", "mariadb", "mariadb or postgresql")
	how := flag.String("how", "all", "all: everything while they wait. changed: only the tables that changed since a first copy. follow: the new one follows. replica: MariaDB follows by its own means. cost: what being ready to be followed costs. odd: what is in real databases, too. dump: how long a backup reads it")
	megabytes := flag.Int("mb", 50, "how large the shop is")
	perSecond := flag.Int("orders", 20, "how many orders a second")
	quiet := flag.Bool("quiet", false, "a site that sells nothing: only its options, sessions and visits change")
	trip := flag.Duration("trip", time.Millisecond, "how long the way there and back takes")
	bits := flag.Int64("line", 1_000_000_000, "how many bits a second fit through")
	dir := flag.String("dir", "", "where the two servers may be: a folder that is deleted afterwards")
	port := flag.Int("port", 21000, "the first of two free ports")
	flag.Parse()
	var e engine = maria{}
	if *which == "postgresql" {
		e = postgres{}
	}
	if *dir == "" {
		return errors.New("--dir is needed")
	}
	if err := os.Mkdir(*dir, 0o755); err != nil { //nolint:gosec // a spike's folder
		return err
	}
	defer func() { _ = os.RemoveAll(*dir) }()
	// Whoever ends this early ends the servers, too.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *how == "odd" {
		return odd(ctx, e, *dir, *port)
	}
	if *how == "dump" {
		return dumps(ctx, e, *dir, *port, *megabytes, *perSecond)
	}
	if *how == "cost" {
		return cost(ctx, e, *dir, *port, *megabytes)
	}
	what := "a shop"
	if *quiet {
		what = "a site"
	}
	fmt.Print(what, " | ")
	return move(ctx, e, *how, *dir, *port, *megabytes, *perSecond, *quiet, *trip, *bits)
}

func begin(ctx context.Context, e engine, dir string, port, id int, follow bool) (*server, error) {
	s, err := e.start(ctx, dir, port, id, follow)
	if err != nil {
		return nil, err
	}
	d, err := e.open(port, "")
	if err != nil {
		return s, err
	}
	defer func() { _ = d.Close() }()
	if err := ready(ctx, d); err != nil {
		return s, err
	}
	if e.name() == "PostgreSQL" {
		_, err = d.ExecContext(ctx, "CREATE DATABASE "+shop)
	}
	return s, err
}

// pair starts two servers, with a line between them. Done ends them.
func pair(ctx context.Context, e engine, dir string, port int, follows bool, trip time.Duration, bits int64) (*way, func(), error) {
	w := &way{dir: dir, bPort: port + 1}
	var ends []func()
	done := func() {
		for _, end := range ends {
			end()
		}
	}
	for i, n := range []string{"a", "b"} {
		s, err := begin(ctx, e, filepath.Join(dir, n), port+i, i+1, follows)
		if s != nil {
			ends = append(ends, s.stop)
		}
		if err != nil {
			return w, done, fmt.Errorf("server %s: %w", n, err)
		}
	}
	l, err := line.New(ctx, "127.0.0.1:0", fmt.Sprintf("127.0.0.1:%d", port), trip, bits)
	if err != nil {
		return w, done, err
	}
	ends = append(ends, func() { _ = l.Close() })
	w.line, w.aPort = l, l.Port()
	for _, d := range []struct {
		d    **sql.DB
		port int
	}{{&w.a, port}, {&w.b, port + 1}, {&w.aRoot, w.aPort}, {&w.bRoot, port + 1}} {
		if *d.d, err = e.open(d.port, shop); err != nil {
			return w, done, err
		}
	}
	return w, done, nil
}

func move(ctx context.Context, e engine, how, dir string, port, megabytes, perSecond int, quiet bool, trip time.Duration, bits int64) error {
	follows := how == "follow" || how == "replica"
	if how == "replica" {
		if e.name() != "MariaDB" {
			return errors.New("only MariaDB has two ways to follow")
		}
		e = replica{}
	}
	w, done, err := pair(ctx, e, dir, port, follows, trip, bits)
	defer done()
	if err != nil {
		return err
	}
	if err := fill(ctx, e, w.a, megabytes); err != nil {
		return err
	}

	g := &gate{to: w.a}
	c := order(ctx, e, g, perSecond, quiet)
	time.Sleep(2 * time.Second)

	// While the shop goes on.
	began := time.Now()
	var before map[string]string
	switch how {
	case "changed":
		if before, err = e.marks(ctx, w.aRoot); err == nil {
			// MariaDB's mark is the second of the last change.
			time.Sleep(1100 * time.Millisecond)
			err = e.copyAll(ctx, w, nil)
		}
	case "follow", "replica":
		err = e.follow(ctx, w)
	}
	if err != nil {
		return err
	}
	first := time.Since(began)
	time.Sleep(3 * time.Second)

	// While everybody waits.
	g.mu.Lock()
	held := time.Now()
	_ = w.a.Close()
	again := allTables
	switch how {
	case "all":
		err = e.copyAll(ctx, w, nil)
	case "changed":
		var now map[string]string
		// PostgreSQL counts what was done once whoever did it has gone.
		time.Sleep(100 * time.Millisecond)
		if now, err = e.marks(ctx, w.aRoot); err == nil {
			again = nil
			for t, m := range now {
				if m != before[t] {
					again = append(again, t)
				}
			}
			err = e.copyAll(ctx, w, again)
		}
	case "follow", "replica":
		again = nil
		err = e.catchUp(ctx, w)
	}
	if err != nil {
		return err
	}
	pause := time.Since(held)

	// Nobody has written since, so both have to be the same. That is no part of the move.
	same := true
	for _, t := range allTables {
		x, err := e.sum(ctx, w.aRoot, t)
		if err != nil {
			return err
		}
		y, err := e.sum(ctx, w.bRoot, t)
		if err != nil {
			return err
		}
		if x != y {
			same = false
			fmt.Printf("  %s differs: %s there, %s here\n", t, x, y)
		}
	}
	if follows {
		if err := e.unfollow(ctx, w); err != nil {
			return err
		}
	}
	g.to = w.b
	g.mu.Unlock()
	time.Sleep(2 * time.Second)
	c.end()
	missing, twice, err := c.lost(ctx, w.b)
	if err != nil {
		return err
	}
	fmt.Printf("%s | %s | %d MB | pause %.2f s | first copy %.1f s | %d orders, %d failed, %d missing, %d twice | the same: %v | copied in the pause: %d of %d tables, %d MB over the line in all\n",
		e.name(), how, megabytes, pause.Seconds(), first.Seconds(), len(c.done), len(c.failed), missing, twice, same, len(again), len(allTables), w.line.Sent()>>20)
	if len(c.failed) > 0 {
		fmt.Println("  the first that failed:", c.failed[0])
	}
	return nil
}
