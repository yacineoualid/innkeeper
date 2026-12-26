// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/sockowner"
)

const (
	// File has what ik-mail knows; the agent writes it.
	File = "/etc/innkeeper/mail/known.json"
	// Dir is where Postfix finds ik-mail, below its queue: its programs see
	// nothing else.
	Dir = "/var/spool/postfix/innkeeper"
	// TablesSocket and FilterSocket are in Dir.
	TablesSocket = "tables"
	FilterSocket = "filter"
)

// Config says where ik-mail listens and what it reads.
type Config struct {
	File, Dir string
	// Judge is Rspamd's socket, and Learn where messages to learn from come in; empty
	// for none.
	Judge, Learn string
	// Reports is the folder for what others report about the domains here; empty to take
	// none.
	Reports string
	Log     *slog.Logger
}

// Run serves Postfix until ctx ends.
func Run(ctx context.Context, c Config) error {
	known := &store{file: c.File}
	if _, err := known.now(); err != nil {
		c.Log.Warn("nothing is known of this server's mail yet", "error", err)
	}
	j := newJudge(c.Judge)
	f := &filter{known: known, limits: &limits{}, judge: j, log: c.Log, owner: sockowner.Of, local: (&machine{}).has}
	if c.Reports != "" {
		f.reports = &reports{dir: c.Reports, taken: &limits{within: 24 * time.Hour}, now: time.Now}
	}
	var servers []net.Listener
	defer func() {
		for _, ln := range servers {
			_ = ln.Close()
		}
	}()
	open := func(p string, mode os.FileMode) (net.Listener, error) {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		ln, err := (&net.ListenConfig{}).Listen(ctx, "unix", p)
		if err != nil {
			return nil, err
		}
		servers = append(servers, ln)
		if err := os.Chmod(p, mode); err != nil {
			return nil, err
		}
		return ln, nil
	}
	// The folder of these lets in Postfix's programs only.
	tables, err := open(filepath.Join(c.Dir, TablesSocket), 0o660)
	if err != nil {
		return fmt.Errorf("maild: %w", err)
	}
	messages, err := open(filepath.Join(c.Dir, FilterSocket), 0o660)
	if err != nil {
		return fmt.Errorf("maild: %w", err)
	}
	ended := make(chan error, 3)
	if c.Learn != "" {
		// Everybody can knock here: the kernel says who it is.
		learn, err := open(c.Learn, 0o666)
		if err != nil {
			return fmt.Errorf("maild: %w", err)
		}
		l := &learner{known: known, judge: j, taught: &limits{within: 24 * time.Hour}, most: learnsADay, peer: peerOf, log: c.Log}
		go func() { ended <- serveLearner(ctx, learn, l) }()
	}
	go func() { ended <- serveTables(tables, known, c.Log) }()
	go func() { ended <- serveMilter(messages, f.begin, c.Log) }()
	select {
	case <-ctx.Done():
		return nil
	case err := <-ended:
		return err
	}
}

// machine knows this machine's addresses, and looks again now and then.
type machine struct {
	mu   sync.Mutex
	at   time.Time
	have map[netip.Addr]bool
}

const addressesFor = time.Minute

func (m *machine) has(a netip.Addr) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if time.Since(m.at) > addressesFor {
		m.have, m.at = map[netip.Addr]bool{}, time.Now()
		all, _ := net.InterfaceAddrs()
		for _, in := range all {
			if p, err := netip.ParsePrefix(in.String()); err == nil {
				m.have[p.Addr().Unmap()] = true
			}
		}
	}
	return m.have[a.Unmap()]
}
