// SPDX-License-Identifier: AGPL-3.0-only

// Package dump runs the database engines' own programs that write what is in
// a database to a file (ADR-0028, decision 8).
package dump

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Request is a database to dump, and who dumps it.
type Request struct {
	// Database is its name, which the caller has checked.
	Database string
	// User is a temporary user of the database, never the administrator, and
	// Password its password.
	User, Password string
	// As is the Linux user that the program runs as; nil for the agent's own.
	As *syscall.Credential
	// Create makes the file with a suffix, such as ".sql".
	Create func(suffix string) (io.WriteCloser, error)
}

// Write makes a file and has fill write it.
func (r Request) Write(suffix string, fill func(io.Writer) error) error {
	f, err := r.Create(suffix)
	if err != nil {
		return err
	}
	return errors.Join(fill(f), f.Close())
}

// Run writes what a program prints to a file. The program gets the variables
// in env and no others of the agent's.
func (r Request) Run(ctx context.Context, suffix string, env []string, name string, args ...string) error {
	return r.Write(suffix, func(w io.Writer) error {
		cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // no shell; names are checked before they get here
		cmd.Dir = "/"
		cmd.Env = append([]string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}, env...)
		if r.As != nil {
			cmd.SysProcAttr = &syscall.SysProcAttr{Credential: r.As}
		}
		cmd.WaitDelay = 10 * time.Second
		out := &writer{w: w}
		stderr := &Tail{}
		cmd.Stdout, cmd.Stderr = out, stderr
		err := cmd.Run()
		switch {
		case err == nil:
			return nil
		case out.err != nil:
			return out.err // the program only says that nobody reads it
		case ctx.Err() != nil:
			return ctx.Err()
		case stderr.String() != "":
			return &ProgramError{Said: stderr.String()}
		}
		return fmt.Errorf("%s: %w", name, err)
	})
}

// writer remembers why writing failed.
type writer struct {
	w   io.Writer
	err error
}

func (w *writer) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	if err != nil && w.err == nil {
		w.err = err
	}
	return n, err
}

// Tail keeps the last kilobyte that is written to it, to say why a program
// failed.
type Tail struct{ b bytes.Buffer }

func (t *Tail) Write(p []byte) (int, error) {
	t.b.Write(p)
	if extra := t.b.Len() - 1024; extra > 0 {
		t.b.Next(extra)
	}
	return len(p), nil
}

// String is what it kept, as one line.
func (t *Tail) String() string {
	return strings.Join(strings.Fields(strings.ToValidUTF8(t.b.String(), "?")), " ")
}

// LoadRequest is a database to fill from the files of a dump.
type LoadRequest struct {
	// Database is its name, which the caller has checked.
	Database string
	// Open opens the file with a suffix, such as ".sql".
	Open func(suffix string) (*os.File, error)
	// As is the Linux user that the engine's program runs as; nil for the
	// agent's own.
	As *syscall.Credential
}

// ScriptRequest is a dump to write as SQL.
type ScriptRequest struct {
	// Database is its name, which the caller has checked.
	Database string
	// Copy writes the dump's file with a suffix, such as ".sql".
	Copy func(ctx context.Context, suffix string, w io.Writer) error
	// As is as in LoadRequest.
	As *syscall.Credential
}

// Pipe has take read what give writes. If take ends first, it knows why.
func Pipe(give func(io.Writer) error, take func(io.Reader) error) error {
	out, in := io.Pipe()
	w := &writer{w: in}
	done := make(chan error, 1)
	go func() {
		err := give(w)
		_ = in.CloseWithError(err)
		done <- err
	}()
	taken := take(out)
	_ = out.Close()
	if err := <-done; err != nil && w.err == nil {
		return err // what was written ended too early for that reason
	}
	return taken
}

// ProgramError is what a program said when it failed: the end of it, as one
// line.
type ProgramError struct{ Said string }

func (e *ProgramError) Error() string { return e.Said }

// PartialError says what a dump lacks that can be used all the same.
type PartialError struct{ Missing string }

func (e *PartialError) Error() string { return e.Missing }
