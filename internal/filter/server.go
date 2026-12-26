// SPDX-License-Identifier: AGPL-3.0-only

package filter

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"runtime"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/attackfilter"
)

const (
	// perProject is how many requests of a project are looked at at once, and patience how
	// long others wait for that (decision 12).
	perProject = 2
	patience   = 10 * time.Second
	// maxQuestion is more than a request that the edge shows.
	maxQuestion = 1 << 20
	// flushEvery is how often the lists go to the disk.
	flushEvery = 5 * time.Second
)

// Server answers the edge.
type Server struct {
	Judge *Judge
	Lists *Lists
	Log   *slog.Logger

	// work has room for as many requests as there are processors for it.
	work   chan struct{}
	wait   time.Duration
	mu     sync.Mutex
	places map[string]*places
}

type places struct {
	room chan struct{}
	n    int // how many have or want one
}

// NewServer returns a server that keeps its lists in a directory.
func NewServer(dir string, log *slog.Logger) *Server {
	return &Server{
		Judge: NewJudge(), Lists: &Lists{Dir: dir}, Log: log,
		work: make(chan struct{}, runtime.GOMAXPROCS(0)), wait: patience, places: map[string]*places{},
	}
}

// Serve answers until ctx ends.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	// The rules take a moment to read, which nobody should wait for.
	if _, err := s.Judge.waf(false); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()
	go func() {
		t := time.NewTicker(flushEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.flush()
			}
		}
	}()
	defer s.flush()
	for {
		c, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go s.talk(ctx, c)
	}
}

func (s *Server) flush() {
	if err := s.Lists.Flush(); err != nil {
		s.Log.Error("cannot keep the lists of attacks", "error", err)
	}
}

func (s *Server) talk(ctx context.Context, c net.Conn) {
	defer func() { _ = c.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	r := bufio.NewReaderSize(c, 32<<10)
	for {
		line, err := attackfilter.ReadLine(r, maxQuestion)
		if err != nil {
			return
		}
		var q attackfilter.Question
		if err := json.Unmarshal(line, &q); err != nil {
			s.Log.Error("the edge asks something else", "error", err)
			return
		}
		// While it ends, it answers nobody: the edge asks again, or goes on without it.
		// "Busy" would have a visitor refused who did nothing.
		if ctx.Err() != nil {
			return
		}
		a := s.answer(ctx, &q)
		if a.Busy && ctx.Err() != nil {
			return
		}
		b, err := json.Marshal(a)
		if err != nil {
			return
		}
		_ = c.SetWriteDeadline(time.Now().Add(patience))
		if _, err := c.Write(append(b, '\n')); err != nil {
			return
		}
	}
}

func (s *Server) answer(ctx context.Context, q *attackfilter.Question) attackfilter.Answer {
	leave, err := s.enter(ctx, q.Project)
	if err != nil {
		return attackfilter.Answer{Busy: true}
	}
	found, err := s.look(q)
	leave()
	if err != nil {
		s.Log.Error("cannot look at a request", "site", q.Site, "error", err)
		return attackfilter.Answer{}
	}
	if len(found) == 0 {
		return attackfilter.Answer{}
	}
	s.Lists.Add(q, found)
	return attackfilter.Answer{Attack: true}
}

// look has the judge look. A fault in a library must not end the answers for all sites.
func (s *Server) look(q *attackfilter.Question) (found []Finding, err error) {
	defer func() {
		if p := recover(); p != nil {
			s.Log.Error("the rules failed", "site", q.Site, "panic", p)
			found, err = nil, errors.New("the rules failed")
		}
	}()
	return s.Judge.Look(q)
}

var errBusy = errors.New("the project has too many requests waiting")

// enter waits for a place of the project's, then for a processor.
func (s *Server) enter(ctx context.Context, project string) (leave func(), err error) {
	s.mu.Lock()
	p := s.places[project]
	if p == nil {
		p = &places{room: make(chan struct{}, perProject)}
		s.places[project] = p
	}
	p.n++
	s.mu.Unlock()
	gone := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if p.n--; p.n == 0 {
			delete(s.places, project)
		}
	}
	t := time.NewTimer(s.wait)
	defer t.Stop()
	for i, room := range []chan struct{}{p.room, s.work} {
		select {
		case room <- struct{}{}:
			continue
		case <-t.C:
			err = errBusy
		case <-ctx.Done():
			err = ctx.Err()
		}
		if i == 1 {
			<-p.room
		}
		gone()
		return nil, err
	}
	return func() {
		<-s.work
		<-p.room
		gone()
	}, nil
}
