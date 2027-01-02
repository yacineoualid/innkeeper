// SPDX-License-Identifier: AGPL-3.0-only

// Command make makes the list of known holes in WordPress (ADR-0089). It reads the CVE list from its standard input, as
// git archive writes it, and writes the list into a folder:
//
//	git -C cvelistV5 archive HEAD cves | go run ./internal/holes/maker/make -of "$(git -C cvelistV5 rev-parse HEAD)" -names names.json.gz -last last.json.gz DIR
//
// The names of WordPress.org's plugins are asked for once a day, and kept in the file of -names.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"time"

	"github.com/yacineoualid/innkeeper/internal/holes"
	"github.com/yacineoualid/innkeeper/internal/holes/maker"
)

// namesKept is how long the names are good for, a little less than a day.
const namesKept = 22 * time.Hour

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "make the list of known holes:", err)
		os.Exit(1) //nolint:gocritic // nothing is left to do
	}
}

func run(ctx context.Context) error {
	of := flag.String("of", "", "the state of the CVE list, by its commit")
	names := flag.String("names", "", "where the names of WordPress.org's plugins and themes are kept")
	last := flag.String("last", "", "the list of before, if there is one: a new one with far fewer holes is none")
	flag.Parse()
	if flag.NArg() != 1 || *of == "" || *names == "" {
		flag.Usage()
		return errors.New("wrong arguments")
	}
	now := time.Now()
	w := &maker.WordPress{Client: http.DefaultClient, API: "https://api.wordpress.org", Pause: 300 * time.Millisecond}
	n, err := readNames(*names)
	if err != nil || now.Sub(n.Made).Abs() > namesKept {
		if n, err = w.Names(ctx, now); err != nil {
			return err
		}
		if err := writeNames(*names, n); err != nil {
			return err
		}
	}
	m := &maker.Maker{Names: n, Newest: w.Newest, Now: now}
	if m.Safe, err = w.Safe(ctx); err != nil {
		return err
	}
	l, err := m.Make(ctx, bufio.NewReaderSize(os.Stdin, 1<<20), *of)
	if err != nil {
		return err
	}
	if err := compare(l, *last); err != nil {
		return err
	}
	packed, err := l.Pack()
	if err != nil {
		return err
	}
	// As each installation will read it.
	if _, err := holes.Read(packed); err != nil {
		return err
	}
	for _, way := range slices.Sorted(maps.Keys(m.Ways)) {
		fmt.Printf("%7d %s\n", m.Ways[way], way)
	}
	fmt.Printf("%d holes in %d plugins, %d themes and %d titles, and %d in WordPress: %d KB\n", l.Count(), len(l.Plugins), len(l.Themes), len(l.Titles), len(l.Core.Holes), len(packed)>>10)
	return os.WriteFile(filepath.Join(flag.Arg(0), holes.File), packed, 0o644) //nolint:gosec // it is public
}

// compare stops a list that lost a tenth of its holes: the CVE list has a new form, or was not whole.
func compare(l *holes.List, file string) error {
	if l.Count() < 20_000 {
		return fmt.Errorf("there are %d holes only", l.Count())
	}
	if file == "" {
		return nil
	}
	b, err := os.ReadFile(file) //nolint:gosec // named by who runs it
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	before, err := holes.Read(b)
	if errors.Is(err, holes.ErrFormat) {
		return nil
	}
	if err != nil {
		return err
	}
	if l.Count() < before.Count()*9/10 {
		return fmt.Errorf("there are %d holes, and there were %d", l.Count(), before.Count())
	}
	return nil
}

func readNames(file string) (*maker.Names, error) {
	f, err := os.Open(file) //nolint:gosec // named by who runs it
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	n := &maker.Names{}
	return n, json.NewDecoder(io.LimitReader(z, 256<<20)).Decode(n)
}

func writeNames(file string, n *maker.Names) error {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if err := json.NewEncoder(z).Encode(n); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	return os.WriteFile(file, b.Bytes(), 0o644) //nolint:gosec // it is public
}
