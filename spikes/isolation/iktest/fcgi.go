// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// A minimal FastCGI client, enough to send GET requests to PHP-FPM without
// a web server in between.

const (
	fcgiBeginRequest = 1
	fcgiEndRequest   = 3
	fcgiParams       = 4
	fcgiStdin        = 5
	fcgiStdout       = 6
	fcgiStderr       = 7
	fcgiResponder    = 1
)

func fcgiRecord(w *bytes.Buffer, typ byte, content []byte) {
	w.Write([]byte{1, typ, 0, 1})
	_ = binary.Write(w, binary.BigEndian, uint16(len(content))) //nolint:gosec // records are small
	w.Write([]byte{0, 0})
	w.Write(content)
}

func fcgiPair(w *bytes.Buffer, k, v string) {
	for _, n := range []int{len(k), len(v)} {
		if n < 128 {
			w.WriteByte(byte(n)) //nolint:gosec // n < 128
		} else {
			_ = binary.Write(w, binary.BigEndian, uint32(n)|1<<31) //nolint:gosec // short strings
		}
	}
	w.WriteString(k)
	w.WriteString(v)
}

// fcgiGet sends one GET request for script and returns the response body
// after the headers, and the status ("200" when PHP-FPM sends none).
func fcgiGet(ctx context.Context, socket, script string) (string, []byte, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = conn.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}

	var req, params bytes.Buffer
	fcgiRecord(&req, fcgiBeginRequest, []byte{0, fcgiResponder, 0, 0, 0, 0, 0, 0})
	for _, kv := range [][2]string{
		{"SCRIPT_FILENAME", script},
		{"SCRIPT_NAME", "/" + filepath.Base(script)},
		{"REQUEST_URI", "/" + filepath.Base(script)},
		{"DOCUMENT_ROOT", filepath.Dir(script)},
		{"REQUEST_METHOD", "GET"},
		{"QUERY_STRING", ""},
		{"SERVER_PROTOCOL", "HTTP/1.1"},
		{"GATEWAY_INTERFACE", "CGI/1.1"},
		{"SERVER_NAME", "localhost"},
		{"SERVER_PORT", "80"},
		{"REMOTE_ADDR", "127.0.0.1"},
		{"CONTENT_LENGTH", "0"},
	} {
		fcgiPair(&params, kv[0], kv[1])
	}
	fcgiRecord(&req, fcgiParams, params.Bytes())
	fcgiRecord(&req, fcgiParams, nil)
	fcgiRecord(&req, fcgiStdin, nil)
	if _, err := conn.Write(req.Bytes()); err != nil {
		return "", nil, err
	}

	var stdout, stderr bytes.Buffer
	hdr := make([]byte, 8)
	for {
		if _, err := io.ReadFull(conn, hdr); err != nil {
			return "", nil, fmt.Errorf("read: %w", err)
		}
		n := int(binary.BigEndian.Uint16(hdr[4:6])) + int(hdr[6])
		body := make([]byte, n)
		if _, err := io.ReadFull(conn, body); err != nil {
			return "", nil, fmt.Errorf("read: %w", err)
		}
		body = body[:binary.BigEndian.Uint16(hdr[4:6])]
		switch hdr[1] {
		case fcgiStdout:
			stdout.Write(body)
		case fcgiStderr:
			stderr.Write(body)
		case fcgiEndRequest:
			head, rest, _ := bytes.Cut(stdout.Bytes(), []byte("\r\n\r\n"))
			status := "200"
			for l := range strings.SplitSeq(string(head), "\r\n") {
				if v, ok := strings.CutPrefix(l, "Status: "); ok {
					status, _, _ = strings.Cut(v, " ")
				}
			}
			if stderr.Len() > 0 && status == "200" {
				status = "200 (stderr: " + strings.TrimSpace(stderr.String()) + ")"
			}
			return status, rest, nil
		}
	}
}

func fcgiCmd(args []string) int {
	fs := flag.NewFlagSet("fcgi", flag.ExitOnError)
	socket := fs.String("socket", "", "PHP-FPM's socket")
	script := fs.String("script", "", "the script's absolute path")
	_ = fs.Parse(args)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	status, body, err := fcgiGet(ctx, *socket, *script)
	if err != nil {
		return fail("%v", err)
	}
	if status != "200" {
		fmt.Fprintf(os.Stderr, "iktest: status %s\n", status)
	}
	_, _ = os.Stdout.Write(body)
	return 0
}

// probeCmd sends requests for a while, a few at a time, and prints the
// latencies as JSON.
func probeCmd(args []string) int {
	fs := flag.NewFlagSet("probe", flag.ExitOnError)
	socket := fs.String("socket", "", "PHP-FPM's socket")
	script := fs.String("script", "", "the script's absolute path")
	duration := fs.Duration("duration", 20*time.Second, "how long")
	conc := fs.Int("concurrency", 2, "requests in flight")
	gap := fs.Duration("gap", 20*time.Millisecond, "pause after each request")
	_ = fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()
	var mu sync.Mutex
	var lat []time.Duration
	var errs int
	var firstErr string
	var wg sync.WaitGroup
	for range *conc {
		wg.Go(func() {
			for ctx.Err() == nil {
				rctx, rcancel := context.WithTimeout(ctx, 10*time.Second)
				start := time.Now()
				status, _, err := fcgiGet(rctx, *socket, *script)
				d := time.Since(start)
				rcancel()
				if ctx.Err() != nil {
					return
				}
				mu.Lock()
				if err != nil || status != "200" {
					errs++
					if firstErr == "" {
						firstErr = fmt.Sprint(status, " ", err)
					}
				} else {
					lat = append(lat, d)
				}
				mu.Unlock()
				time.Sleep(*gap)
			}
		})
	}
	wg.Wait()
	slices.Sort(lat)
	pct := func(p float64) float64 {
		if len(lat) == 0 {
			return 0
		}
		return float64(lat[int(p*float64(len(lat)-1))].Microseconds()) / 1000
	}
	res := map[string]any{
		"requests": len(lat), "errors": errs, "first_error": firstErr,
		"p50_ms": pct(0.50), "p95_ms": pct(0.95), "p99_ms": pct(0.99), "max_ms": pct(1),
	}
	if err := json.NewEncoder(os.Stdout).Encode(res); err != nil {
		return fail("%v", err)
	}
	if len(lat) == 0 {
		return fail("no request succeeded: %s", firstErr)
	}
	return 0
}

// sliceCmd prints the statistics of an account's slice that show limits
// being hit, one "file.key=value" or "file=value" per line.
func sliceCmd(args []string) int {
	fs := flag.NewFlagSet("slice", flag.ExitOnError)
	uid := fs.Int("uid", 0, "the account's user ID")
	root := fs.String("root", "/sys/fs/cgroup/user.slice", "where the user slices are")
	_ = fs.Parse(args)
	dir := filepath.Join(*root, fmt.Sprintf("user-%d.slice", *uid))
	files := map[string][]string{
		"cpu.stat":      {"usage_usec", "nr_throttled", "throttled_usec"},
		"memory.events": {"high", "max", "oom", "oom_kill"},
		"pids.events":   {"max"},
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		b, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // a cgroup file
		if err != nil {
			fmt.Printf("%s: %v\n", name, short(err))
			continue
		}
		for l := range strings.SplitSeq(string(b), "\n") {
			k, v, _ := strings.Cut(l, " ")
			if slices.Contains(files[name], k) {
				fmt.Printf("%s.%s=%s\n", name, k, v)
			}
		}
	}
	for _, name := range []string{"memory.peak", "pids.peak", "memory.max", "pids.max", "cpu.max"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err == nil { //nolint:gosec // a cgroup file
			fmt.Printf("%s=%s\n", name, strings.TrimSpace(string(b)))
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "io.stat")); err == nil { //nolint:gosec // a cgroup file
		var w, r int64
		for l := range strings.SplitSeq(string(b), "\n") {
			for f := range strings.FieldsSeq(l) {
				var n int64
				if _, err := fmt.Sscanf(f, "wbytes=%d", &n); err == nil {
					w += n
				}
				if _, err := fmt.Sscanf(f, "rbytes=%d", &n); err == nil {
					r += n
				}
			}
		}
		fmt.Printf("io.stat.wbytes=%d\nio.stat.rbytes=%d\n", w, r)
	}
	return 0
}
