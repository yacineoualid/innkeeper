// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// noiseCmd makes one kind of noise for a while, as a noisy neighbour would,
// and prints what it managed.
func noiseCmd(args []string) int {
	if len(args) == 0 {
		return fail("noise cpu|mem|fork|disk")
	}
	kind := args[0]
	fs := flag.NewFlagSet("noise "+kind, flag.ExitOnError)
	duration := fs.Duration("duration", 30*time.Second, "how long")
	workers := fs.Int("workers", 2*runtime.NumCPU(), "cpu: busy goroutines")
	step := fs.Int("step-mib", 64, "mem: MiB to add at a time")
	dir := fs.String("dir", os.Getenv("HOME"), "disk: where to write")
	fileMiB := fs.Int("file-mib", 1024, "disk: size of the file, rewritten in a loop")
	_ = fs.Parse(args[1:])

	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()
	switch kind {
	case "cpu":
		return noiseCPU(ctx, *workers)
	case "mem":
		return noiseMem(ctx, *step)
	case "fork":
		return noiseFork(ctx)
	case "disk":
		return noiseDisk(ctx, *dir, *fileMiB)
	default:
		return fail("unknown noise %q", kind)
	}
}

func noiseCPU(ctx context.Context, workers int) int {
	var rounds atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			sum := sha256.Sum256(nil)
			for ctx.Err() == nil {
				for range 1000 {
					sum = sha256.Sum256(sum[:])
				}
				rounds.Add(1)
			}
		})
	}
	wg.Wait()
	fmt.Printf("cpu: %d workers, %d rounds\n", workers, rounds.Load())
	return 0
}

// noiseMem allocates and touches memory until the deadline or until the
// kernel stops it. It prints its progress as it goes, because the
// out-of-memory killer ends it without warning.
func noiseMem(ctx context.Context, stepMiB int) int {
	var held [][]byte
	for ctx.Err() == nil {
		b := make([]byte, stepMiB<<20)
		for i := 0; i < len(b); i += 4096 {
			b[i] = 1
		}
		held = append(held, b)
		fmt.Printf("mem: %d MiB\n", len(held)*stepMiB)
		time.Sleep(20 * time.Millisecond)
	}
	runtime.KeepAlive(held)
	return 0
}

// noiseFork starts processes that sleep until the deadline, as fast as it
// can, until the kernel refuses more.
func noiseFork(ctx context.Context) int {
	var started, refused int
	var firstErr error
	var cmds []*exec.Cmd
	for ctx.Err() == nil {
		c := exec.CommandContext(ctx, "sleep", "3600") //nolint:gosec // a fixed command
		if err := c.Start(); err != nil {
			refused++
			if firstErr == nil {
				firstErr = err
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		started++
		cmds = append(cmds, c)
	}
	for _, c := range cmds {
		_ = c.Wait()
	}
	fmt.Printf("fork: %d processes started, %d refused (first: %v)\n", started, refused, firstErr)
	return 0
}

// noiseDisk writes a file over and over, syncing every 16 MiB, and prints
// the rate it reached.
func noiseDisk(ctx context.Context, dir string, fileMiB int) int {
	p := filepath.Join(dir, fmt.Sprintf(".ik-spike-disk-%d", os.Getpid()))
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // the spike's own file
	if err != nil {
		return fail("disk: %v", err)
	}
	defer func() { _ = f.Close(); _ = os.Remove(p) }() //nolint:gosec // the spike's own file
	buf := make([]byte, 1<<20)
	for i := range buf {
		buf[i] = byte(i)
	}
	start := time.Now()
	var written int64
	for ctx.Err() == nil {
		if written%(int64(fileMiB)<<20) == 0 {
			if _, err := f.Seek(0, 0); err != nil {
				return fail("disk: %v", err)
			}
		}
		if _, err := f.Write(buf); err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				break
			}
			fmt.Printf("disk: write stopped: %v\n", err)
			break
		}
		written += int64(len(buf))
		if written%(16<<20) == 0 {
			_ = f.Sync()
		}
	}
	secs := time.Since(start).Seconds()
	fmt.Printf("disk: %d MiB in %.1f s, %.1f MiB/s\n", written>>20, secs, float64(written>>20)/secs)
	return 0
}
