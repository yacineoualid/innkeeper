// SPDX-License-Identifier: AGPL-3.0-only

// Command load drives the edge spike's experiments (see ../../README.md):
//
//	load certs   -n 1000 -c 50          first request to n new hosts
//	load unknown                        a host that is not a site
//	load get     -host site-0000.test   one request, and how it ended
//	load soak    -n 1000 -c 32 -d 30s   keep-alive traffic over n hosts (-every 30s: memory)
//	load cutover -c 32 -d 20s           move one site from A to B under load
//	load reload  -n 1000 -c 32 -d 20s   replace the routing table every 200 ms
//
// Every request goes to the edge address, with the host name in SNI and the
// Host header, and the edge's certificate is checked against the ACME
// server's root.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type options struct {
	edge, control, root, backendA, backendB string
	host                                    string
	n, c                                    int
	d, interval, syncTime, every            time.Duration
}

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: load certs|unknown|get|soak|cutover|reload [flags]")
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	var o options
	fs.StringVar(&o.edge, "edge", "127.0.0.1:8443", "edge address")
	fs.StringVar(&o.control, "control", "http://127.0.0.1:2020", "edge control API")
	fs.StringVar(&o.root, "root", "", "PEM file of the ACME server's root")
	fs.StringVar(&o.host, "host", "not-a-site.test", "host name (get, unknown)")
	fs.StringVar(&o.backendA, "a", "127.0.0.1:9001", "backend A")
	fs.StringVar(&o.backendB, "b", "127.0.0.1:9002", "backend B")
	fs.IntVar(&o.n, "n", 1000, "number of hosts")
	fs.IntVar(&o.c, "c", 32, "concurrent clients")
	fs.DurationVar(&o.d, "d", 20*time.Second, "duration")
	fs.DurationVar(&o.interval, "interval", 200*time.Millisecond, "time between table replacements (reload)")
	fs.DurationVar(&o.every, "every", 0, "print the edge's memory this often (soak)")
	fs.DurationVar(&o.syncTime, "sync", 100*time.Millisecond, "final sync time while the site is held (cutover)")
	_ = fs.Parse(os.Args[2:])

	switch os.Args[1] {
	case "certs":
		certs(o)
	case "unknown":
		unknown(o)
	case "get":
		fmt.Printf("%s: %s\n", o.host, outcome(get(client(o, nil), o.host)))
	case "soak":
		soak(o)
	case "cutover":
		cutover(o)
	case "reload":
		reload(o)
	default:
		log.Fatal("unknown command; usage: load certs|unknown|get|soak|cutover|reload [flags]")
	}
}

func host(i int) string { return fmt.Sprintf("site-%04d.test", i) }

// conns counts the connections a client opens and those the edge closes.
type conns struct {
	opened, closedByEdge atomic.Int64
}

// conn notes when a read fails on a connection that the client has not
// closed itself: the edge closed it or reset it.
type conn struct {
	net.Conn
	n      *conns
	closed atomic.Bool
	failed atomic.Bool
}

func (c *conn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if err != nil && !c.closed.Load() && c.failed.CompareAndSwap(false, true) {
		c.n.closedByEdge.Add(1)
	}
	return n, err
}

func (c *conn) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}

// client returns an HTTP client that sends every request to the edge.
func client(o options, n *conns) *http.Client {
	pool := x509.NewCertPool()
	if o.root != "" {
		b, err := os.ReadFile(o.root)
		if err != nil {
			log.Fatal(err)
		}
		if !pool.AppendCertsFromPEM(b) {
			log.Fatal("no certificate in ", o.root)
		}
	}
	if n == nil {
		n = new(conns)
	}
	d := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			c, err := d.DialContext(ctx, network, o.edge)
			if err != nil {
				return nil, err
			}
			n.opened.Add(1)
			return &conn{Conn: c, n: n}, nil
		},
		TLSClientConfig:     &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		MaxIdleConnsPerHost: 64,
		IdleConnTimeout:     time.Minute,
	}
	return &http.Client{Transport: tr, Timeout: 30 * time.Second}
}

// change is one replacement of the routing table in the reload test. The
// edge applies it at some moment between sent and done.
type change struct {
	sent, done time.Time
	backend    string
}

type result struct {
	start   time.Time
	latency time.Duration
	status  int
	body    string
	err     error
}

func get(c *http.Client, h string) result {
	r := result{start: time.Now()}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://"+h+"/", nil)
	if err != nil {
		r.err = err
		return r
	}
	resp, err := c.Do(req)
	if err != nil {
		r.err = err
		r.latency = time.Since(r.start)
		return r
	}
	b, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	r.latency = time.Since(r.start)
	r.status = resp.StatusCode
	r.body = strings.TrimSpace(string(b))
	r.err = err
	return r
}

func failed(r result) bool { return r.err != nil || r.status != http.StatusOK }

func pct(lat []time.Duration, p float64) time.Duration {
	if len(lat) == 0 {
		return 0
	}
	s := slices.Clone(lat)
	slices.Sort(s)
	i := int(float64(len(s)-1) * p)
	return s[i]
}

func summary(rs []result) string {
	var lat []time.Duration
	fails := 0
	var firstErr string
	for _, r := range rs {
		lat = append(lat, r.latency)
		if failed(r) {
			fails++
			if firstErr == "" {
				if r.err != nil {
					firstErr = r.err.Error()
				} else {
					firstErr = fmt.Sprintf("status %d: %s", r.status, r.body)
				}
			}
		}
	}
	s := fmt.Sprintf("%d requests, %d failed, latency p50 %s, p99 %s, max %s",
		len(rs), fails, round(pct(lat, 0.5)), round(pct(lat, 0.99)), round(pct(lat, 1)))
	if firstErr != "" {
		s += "; first failure: " + firstErr
	}
	return s
}

func round(d time.Duration) time.Duration {
	if d > time.Second {
		return d.Round(time.Millisecond)
	}
	return d.Round(10 * time.Microsecond)
}

func stats(o options) map[string]any {
	resp, err := controlGet(o, "/stats")
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var m map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		log.Fatal(err)
	}
	return m
}

func mib(v any) string {
	f, _ := v.(float64)
	return fmt.Sprintf("%.1f MiB", f/1024/1024)
}

func printStats(label string, o options) {
	m := stats(o)
	fmt.Printf("  %s: RSS %s, heap %s, %v goroutines, %v certificates allowed, %v refused\n",
		label, mib(m["rss_bytes"]), mib(m["heap_alloc_bytes"]), m["goroutines"], m["certs_allowed"], m["certs_denied"])
}

func controlGet(o options, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, o.control+path, nil)
	if err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(req)
}

func control(o options, method, path string, body io.Reader) (time.Duration, error) {
	req, err := http.NewRequestWithContext(context.Background(), method, o.control+path, body)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("%s %s: %s", method, path, strings.TrimSpace(string(b)))
	}
	return time.Since(start), nil
}

// run sends requests from c workers until stop is closed; next picks the
// host for a worker's i-th request.
func run(cl *http.Client, c int, stop <-chan struct{}, next func(worker, i int) string) []result {
	var mu sync.Mutex
	var all []result
	var wg sync.WaitGroup
	for w := range c {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var mine []result
			for i := 0; ; i++ {
				select {
				case <-stop:
					mu.Lock()
					all = append(all, mine...)
					mu.Unlock()
					return
				default:
				}
				mine = append(mine, get(cl, next(w, i)))
			}
		}()
	}
	wg.Wait()
	return all
}

func certs(o options) {
	fmt.Printf("certs: first request to %d hosts, %d at a time\n", o.n, o.c)
	printStats("before", o)
	cl := client(o, nil)
	jobs := make(chan int)
	results := make([]result, o.n)
	var wg sync.WaitGroup
	start := time.Now()
	for range o.c {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				results[i] = get(cl, host(i))
			}
		}()
	}
	for i := range o.n {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	took := time.Since(start)
	fmt.Printf("  %s\n", summary(results))
	fmt.Printf("  took %s: %.1f hosts a second\n", took.Round(time.Millisecond), float64(o.n)/took.Seconds())
	printStats("after", o)
}

func unknown(o options) {
	before := stats(o)["certs_denied"]
	r := get(client(o, nil), o.host)
	after := stats(o)["certs_denied"]
	fmt.Printf("%s: %s; permission refusals %v -> %v\n", o.host, outcome(r), before, after)
}

// outcome says how a single request ended.
func outcome(r result) string {
	if r.err != nil {
		var cv *tls.CertificateVerificationError
		if errors.As(r.err, &cv) {
			return fmt.Sprintf("certificate refused by the client (%v)", rootCause(r.err))
		}
		return fmt.Sprintf("no answer: %v", rootCause(r.err))
	}
	return fmt.Sprintf("TLS handshake completed, answer %d %q", r.status, r.body)
}

func rootCause(err error) error {
	for {
		u := errors.Unwrap(err)
		if u == nil {
			return err
		}
		err = u
	}
}

func soak(o options) {
	fmt.Printf("soak: %d clients over %d hosts for %s, keep-alive\n", o.c, o.n, o.d)
	printStats("before", o)
	var n conns
	cl := client(o, &n)
	stop := make(chan struct{})
	time.AfterFunc(o.d, func() { close(stop) })
	if o.every > 0 {
		start := time.Now()
		go func() {
			t := time.NewTicker(o.every)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
					printStats("at "+time.Since(start).Round(time.Second).String(), o)
				}
			}
		}()
	}
	rs := run(cl, o.c, stop, func(w, i int) string { return host((w*7919 + i*31) % o.n) })
	fmt.Printf("  %s\n", summary(rs))
	fmt.Printf("  connections: %d opened, %d closed by the edge\n", n.opened.Load(), n.closedByEdge.Load())
	fmt.Printf("  %.0f requests a second\n", float64(len(rs))/o.d.Seconds())
	printStats("after", o)
}

func cutover(o options) {
	h := host(0)
	fmt.Printf("cutover: %d clients on %s for %s; at %s the site is held, drained, synced for %s and released to B\n",
		o.c, h, o.d, o.d/4, o.syncTime)
	var n conns
	cl := client(o, &n)
	stop := make(chan struct{})
	var holdAt, drainedAt, releaseAt time.Time
	var ctlErr error
	go func() {
		time.Sleep(o.d / 4)
		holdAt = time.Now()
		if _, ctlErr = control(o, http.MethodPost, "/hold?host="+h, nil); ctlErr != nil {
			return
		}
		for time.Since(holdAt) < 2*time.Second {
			resp, err := controlGet(o, "/inflight?host="+h)
			if err == nil {
				b, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if strings.TrimSpace(string(b)) == "0" {
					break
				}
			}
			time.Sleep(time.Millisecond)
		}
		drainedAt = time.Now()
		time.Sleep(o.syncTime)
		releaseAt = time.Now()
		_, ctlErr = control(o, http.MethodPost, "/release?host="+h+"&backend="+o.backendB, nil)
	}()
	time.AfterFunc(o.d, func() { close(stop) })
	rs := run(cl, o.c, stop, func(int, int) string { return h })
	if ctlErr != nil {
		log.Fatal(ctlErr)
	}
	byOrigin := map[string]int{}
	var stale, early int
	var heldLat []time.Duration
	for _, r := range rs {
		name, _, _ := strings.Cut(r.body, " ")
		byOrigin[name]++
		if name == "A" && r.start.After(releaseAt) {
			stale++
		}
		if name == "B" && r.start.Before(holdAt) {
			early++
		}
		if !r.start.Before(holdAt) && r.start.Before(releaseAt) {
			heldLat = append(heldLat, r.latency)
		}
	}
	fmt.Printf("  %s\n", summary(rs))
	fmt.Printf("  connections: %d opened, %d closed by the edge\n", n.opened.Load(), n.closedByEdge.Load())
	fmt.Printf("  served by A %d, by B %d; A after the release %d, B before the hold %d\n", byOrigin["A"], byOrigin["B"], stale, early)
	fmt.Printf("  drain %s, hold %s in all; %d requests arrived during the hold, slowest %s\n",
		drainedAt.Sub(holdAt).Round(time.Millisecond), releaseAt.Sub(holdAt).Round(time.Millisecond),
		len(heldLat), round(pct(heldLat, 1)))
}

func reload(o options) {
	fmt.Printf("reload: %d clients over %d hosts for %s; the whole table is replaced every %s, switching every host between A and B\n",
		o.c, o.n, o.d, o.interval)
	var n conns
	cl := client(o, &n)
	// Warm the connections first.
	stop := make(chan struct{})
	time.AfterFunc(2*time.Second, func() { close(stop) })
	run(cl, o.c, stop, func(w, i int) string { return host((w + i*o.c) % o.n) })
	warm, warmClosed := n.opened.Load(), n.closedByEdge.Load()

	var mu sync.Mutex
	var changes []change
	var took []time.Duration
	stop = make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		backend := o.backendA
		t := time.NewTicker(o.interval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
			}
			if backend == o.backendA {
				backend = o.backendB
			} else {
				backend = o.backendA
			}
			routes := make([]map[string]string, o.n)
			for i := range routes {
				routes[i] = map[string]string{"host": host(i), "backend": backend}
			}
			b, _ := json.Marshal(routes)
			sent := time.Now()
			d, err := control(o, http.MethodPut, "/routes", strings.NewReader(string(b)))
			if err != nil {
				log.Fatal(err)
			}
			mu.Lock()
			changes = append(changes, change{sent: sent, done: time.Now(), backend: backend})
			took = append(took, d)
			mu.Unlock()
		}
	}()
	time.AfterFunc(o.d, func() { close(stop) })
	rs := run(cl, o.c, stop, func(w, i int) string { return host((w + i*o.c) % o.n) })
	<-done

	// A request that starts after a replacement has returned must get that
	// replacement's backend. Requests that overlap a replacement could get
	// either backend, so they are not checked.
	name := map[string]string{o.backendA: "A", o.backendB: "B"}
	stale := 0
	for _, r := range rs {
		if failed(r) || changeDuring(changes, r) {
			continue
		}
		want := ""
		for _, c := range changes {
			if c.done.Before(r.start) {
				want = name[c.backend]
			}
		}
		if got, _, _ := strings.Cut(r.body, " "); want != "" && got != want {
			stale++
		}
	}
	fmt.Printf("  %d replacements of %d routes; a replacement took p50 %s, max %s (control API round trip)\n",
		len(changes), o.n, round(pct(took, 0.5)), round(pct(took, 1)))
	fmt.Printf("  %s\n", summary(rs))
	fmt.Printf("  connections: %d opened while warming up, %d more during the replacements; closed by the edge: %d while warming up, %d during the replacements\n",
		warm, n.opened.Load()-warm, warmClosed, n.closedByEdge.Load()-warmClosed)
	fmt.Printf("  stale answers: %d\n", stale)
}

func changeDuring(changes []change, r result) bool {
	end := r.start.Add(r.latency)
	for _, c := range changes {
		if c.sent.Before(end) && c.done.After(r.start) {
			return true
		}
	}
	return false
}
