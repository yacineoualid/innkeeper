// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// cost measures how many orders a database takes as fast as it can, with and
// without the log that others need to follow it, in turns.
func cost(ctx context.Context, e engine, dir string, port, megabytes int) error {
	type one struct {
		s *server
		d *sql.DB
	}
	var both [2]one
	for i, follow := range []bool{false, true} {
		s, err := begin(ctx, e, filepath.Join(dir, fmt.Sprint(i)), port+i, i+1, follow)
		if s != nil {
			defer s.stop()
		}
		if err != nil {
			return err
		}
		d, err := e.open(port+i, shop)
		if err != nil {
			return err
		}
		d.SetMaxIdleConns(16)
		if err := fill(ctx, e, d, megabytes); err != nil {
			return err
		}
		both[i] = one{s, d}
	}
	var results [2][]float64
	var total [2]int64
	size := [2]int64{folder(filepath.Join(dir, "0")), folder(filepath.Join(dir, "1"))}
	for round := range 6 {
		i := round % 2
		var n atomic.Int64
		until := time.Now().Add(6 * time.Second)
		var wg sync.WaitGroup
		for p := range 16 {
			wg.Go(func() {
				for k := 0; time.Now().Before(until); k++ {
					if err := buy(ctx, e, both[i].d, fmt.Sprintf("%d-%d-%d", round, p, k)); err == nil {
						n.Add(1)
					}
				}
			})
		}
		wg.Wait()
		results[i] = append(results[i], float64(n.Load())/6)
		total[i] += n.Load()
	}
	for i, what := range []string{"as it is", "ready to be followed"} {
		slices.Sort(results[i])
		grown := folder(filepath.Join(dir, fmt.Sprint(i))) - size[i]
		fmt.Printf("%s | %s | orders a second: %.0f %.0f %.0f | %.1f KB on the disk for each\n", e.name(), what, results[i][0], results[i][1], results[i][2], float64(grown)/1024/float64(max(1, total[i])))
	}
	return nil
}

func folder(dir string) (n int64) {
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if i, err := d.Info(); err == nil {
				n += i.Size()
			}
		}
		return nil
	})
	return n
}

// dumps measures how long a backup reads a database, while customers order.
func dumps(ctx context.Context, e engine, dir string, port, megabytes, perSecond int) error {
	s, err := begin(ctx, e, filepath.Join(dir, "a"), port, 1, false)
	if s != nil {
		defer s.stop()
	}
	if err != nil {
		return err
	}
	d, err := e.open(port, shop)
	if err != nil {
		return err
	}
	if err := fill(ctx, e, d, megabytes); err != nil {
		return err
	}
	slowest := func(during func() error) (took, longest time.Duration, err error) {
		c := order(ctx, e, &gate{to: d}, perSecond, false)
		time.Sleep(time.Second)
		began := time.Now()
		err = during()
		took = time.Since(began)
		c.end()
		if len(c.failed) > 0 {
			err = fmt.Errorf("an order failed: %s", c.failed[0])
		}
		return took, c.longest, err
	}
	_, before, err := slowest(func() error { time.Sleep(4 * time.Second); return nil })
	if err != nil {
		return err
	}
	took, longest, err := slowest(func() error { return e.dump(ctx, port, "/dev/null") })
	if err != nil {
		return err
	}
	fmt.Printf("%s | a dump of %d MB | %.1f s | the slowest order took %d ms meanwhile, and %d ms without it\n", e.name(), megabytes, took.Seconds(), longest.Milliseconds(), before.Milliseconds())
	return nil
}
