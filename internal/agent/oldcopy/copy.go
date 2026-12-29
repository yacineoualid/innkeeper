// SPDX-License-Identifier: AGPL-3.0-only

package oldcopy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
)

// Program is one of ours in a cage or a sandbox: Cmd runs what Command or MailCommand
// return, and Stop ends it.
type Program struct {
	Cmd  *exec.Cmd
	Stop func()
}

// Send has the old server send a folder: word is what rsync here asks for, in is what goes
// there, out gets what comes, and said what rsync says there of errors.
type Send func(ctx context.Context, word string, in io.Reader, out, said io.Writer) error

// Result is what did not go well with single files, of a copy that went well.
type Result struct {
	// Failed counts the files that did not come along, and Problems has the first of
	// them.
	Failed   uint64
	Problems []Problem
}

// Problem is a file that did not come along.
type Problem struct{ Name, Why string }

// ErrBroke means that the connection broke off, or something else that is worth another
// try. What came stays, and rsync goes on from there.
var ErrBroke = errors.New("the copying broke off")

// ErrRoom means that there is no room for the files.
var ErrRoom = errors.New("there is no more room for its files here")

const (
	maxProblems = 20
	maxAsk      = 64 << 10
	// The statuses with which rsync says that some files did not come along: for an error,
	// and because they went meanwhile.
	statusSome, statusGone = 23, 24
)

// Copy runs a program with a task, and has it talk to the old server. count hears how many
// bytes came in all.
func Copy(ctx context.Context, p Program, t Task, send Send, count func(int64)) (Result, error) {
	task, err := json.Marshal(t)
	if err != nil {
		return Result{}, err
	}
	said, saidThere := &errorLines{dir: t.To}, &errorLines{dir: t.From}
	p.Cmd.Stderr = said
	to, err := p.Cmd.StdinPipe()
	if err != nil {
		return Result{}, err
	}
	from, err := p.Cmd.StdoutPipe()
	if err != nil {
		return Result{}, err
	}
	if err := p.Cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("start the copying: %w", err)
	}
	stop := context.AfterFunc(ctx, func() {
		p.Stop()
		_ = p.Cmd.Process.Kill()
	})
	defer stop()
	sent := func() error {
		defer func() { _ = to.Close() }()
		if _, err := to.Write(append(task, '\n')); err != nil {
			return nil //nolint:nilerr // it ended, and says why
		}
		in := bufio.NewReaderSize(from, maxAsk)
		word, err := asked(in)
		if err != nil {
			return err
		}
		return send(ctx, word, in, &counting{w: to, count: count}, saidThere)
	}()
	if sent != nil {
		// rsync would wait for the other side.
		_, _ = io.Copy(io.Discard, io.LimitReader(from, 1<<30))
	}
	err = p.Cmd.Wait()
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	out, last, room := said.all()
	there, lastThere, _ := saidThere.all()
	out.Failed += there.Failed
	out.Problems = append(out.Problems, there.Problems...)
	var exit *exec.ExitError
	status := 0
	if errors.As(err, &exit) {
		status = exit.ExitCode()
	} else if err != nil {
		return out, err
	}
	var ended *oldserver.FailedError
	switch {
	case room:
		return out, ErrRoom
	case errors.Is(sent, errAsked):
		return out, sent
	case saidThere.nothing:
		return out, errors.New("its folder on the old server is not there, or cannot be read")
	case status == 0 && sent == nil, status == statusSome, status == statusGone:
		if status == statusSome && out.Failed == 0 {
			out.Failed = 1 // it said so in a way that we do not know
			out.Problems = append(out.Problems, Problem{Why: last})
		}
		return out, nil
	case errors.As(sent, &ended) && (ended.Status == 126 || ended.Status == 127):
		return out, errors.New("there is no rsync on the old server: install it there, and try again")
	case errors.As(sent, &ended) && lastThere != "" && !strings.HasPrefix(lastThere, "rsync"):
		return out, sent // it was not rsync that ran there
	}
	if last == "" && sent != nil {
		last = sent.Error()
	}
	return out, fmt.Errorf("%w: %s", ErrBroke, last)
}

var errAsked = errors.New("rsync asks for something else than it should")

// asked reads what rsync wants to run on the other side: only the one word in it that says
// what both sides can do is of any use.
func asked(in *bufio.Reader) (string, error) {
	line, err := in.ReadSlice('\n')
	if err != nil {
		return "", fmt.Errorf("%w: it asks for nothing", errAsked)
	}
	var argv []string
	if json.Unmarshal(line, &argv) != nil || len(argv) < 5 || !slices.Equal(argv[:4], []string{old, "rsync", "--server", "--sender"}) {
		return "", errAsked
	}
	return argv[4], nil
}

type counting struct {
	w     io.Writer
	n     int64
	count func(int64)
}

func (c *counting) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	c.count(c.n)
	return n, err
}

// errorLines reads what rsync says of errors, line by line.
type errorLines struct {
	// dir is the folder that is copied, on that side.
	dir string

	mu   sync.Mutex
	rest []byte
	out  Result
	last string
	// full is set if there is no more room, and nothing if the folder is not there.
	full, nothing bool
}

// fileError is a line of rsync's about one file, such as
//
//	rsync: [sender] send_files failed to open "/home2/anna/x": Permission denied (13)
//	rsync: [receiver] mkstemp "/home/anna/.x.5fJQ2h" failed: File name too long (36)
var fileError = regexp.MustCompile(`^rsync: (?:\[[a-zA-Z]+\] )?[^"]*"(.*)"[^"]*: ([^:"]+) \(([0-9]+)\)$`)

func (e *errorLines) Write(p []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rest = append(e.rest, p...)
	for {
		i := bytes.IndexByte(e.rest, '\n')
		if i < 0 {
			break
		}
		e.line(string(e.rest[:i]))
		e.rest = e.rest[i+1:]
	}
	if len(e.rest) > maxAsk {
		e.rest = nil
	}
	return len(p), nil
}

func (e *errorLines) line(l string) {
	l = strings.TrimSpace(strings.TrimPrefix(l, "innkeeperd: "))
	f := fileError.FindStringSubmatch(l)
	if f == nil {
		// The last words say only that something was said before.
		if l != "" && !strings.HasPrefix(l, "rsync error: some files") && !strings.Contains(l, "skipping") {
			e.last = cut(l)
		}
		return
	}
	if n, _ := strconv.Atoi(f[3]); syscall.Errno(n) == syscall.ENOSPC || syscall.Errno(n) == syscall.EDQUOT { //nolint:gosec // a small number
		e.full = true
	}
	if strings.HasPrefix(l, "rsync: [sender] change_dir ") {
		e.nothing = true
	}
	e.out.Failed++
	if len(e.out.Problems) < maxProblems {
		e.out.Problems = append(e.out.Problems, Problem{Name: cut(strings.TrimPrefix(f[1], strings.TrimSuffix(e.dir, "/")+"/")), Why: cut(f[2])})
	}
}

func cut(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r >= '\u2028' && r <= '\u202e' {
			return '?'
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "") + "…"
	}
	return s
}

func (e *errorLines) all() (Result, string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.rest) > 0 {
		e.line(string(e.rest))
		e.rest = nil
	}
	return e.out, e.last, e.full
}
