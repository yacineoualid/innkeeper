// SPDX-License-Identifier: AGPL-3.0-only

package dump

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

type file struct {
	bytes.Buffer
	fail   error
	closed bool
}

func (f *file) Write(p []byte) (int, error) {
	if f.fail != nil {
		return 0, f.fail
	}
	return f.Buffer.Write(p)
}
func (f *file) Close() error { f.closed = true; return nil }

func TestRun(t *testing.T) {
	t.Setenv("INNKEEPER_SECRET", "mine")
	files := map[string]*file{}
	var full error
	r := Request{Create: func(suffix string) (io.WriteCloser, error) {
		files[suffix] = &file{fail: full}
		return files[suffix], nil
	}}
	run := func(ctx context.Context, script string) error {
		return r.Run(ctx, ".sql", []string{"PW=x"}, "sh", "-c", script)
	}
	if err := run(t.Context(), `env | grep -v PWD | sort; echo warning >&2`); err != nil {
		t.Fatal(err)
	}
	if got := files[".sql"]; got.String() != "LANG=C.UTF-8\nPATH=/usr/bin:/bin\nPW=x\n" && !strings.HasPrefix(got.String(), "LANG=C.UTF-8\nPATH=/usr/bin:/bin\nPW=x\n") || !got.closed || strings.Contains(got.String(), "mine") {
		t.Errorf("wrote %q, closed %v", got.String(), got.closed)
	}
	if err := run(t.Context(), `echo "ERROR 1:  no such
table" >&2; exit 2`); err == nil || err.Error() != "ERROR 1: no such table" {
		t.Errorf("a failure: %v", err)
	}
	if err := run(t.Context(), `exit 3`); err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("a failure without a word: %v", err)
	}
	// The end of a long message is kept.
	if err := run(t.Context(), `yes noise | head -c 100000 >&2; echo; echo "the reason" >&2; exit 1`); err == nil || !strings.HasSuffix(err.Error(), "the reason") || len(err.Error()) > 1100 {
		t.Errorf("a long message: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := run(ctx, `exec sleep 20`); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("too long: %v", err)
	}
	// The disk is the reason, not what the program says of it.
	full = errors.New("not enough room")
	if err := run(t.Context(), `while echo x; do :; done 2>/dev/null; echo "write error" >&2; exit 1`); !errors.Is(err, full) {
		t.Errorf("a full disk: %v", err)
	}
}

// TestPipe: of two halves that fail, the first one knows why.
func TestPipe(t *testing.T) {
	stop, full := errors.New("the network went away"), errors.New("disk quota exceeded")
	for name, tc := range map[string]struct {
		give func(io.Writer) error
		take func(io.Reader) error
		want error
	}{
		"both work":         {func(w io.Writer) error { _, err := io.WriteString(w, "x"); return err }, func(r io.Reader) error { _, err := io.ReadAll(r); return err }, nil},
		"giving fails":      {func(io.Writer) error { return stop }, func(r io.Reader) error { _, err := io.ReadAll(r); return fmt.Errorf("cut short: %w", err) }, stop},
		"taking fails":      {func(w io.Writer) error { _, _ = io.WriteString(w, "xx"); return errors.New("exit status -1") }, func(io.Reader) error { return full }, full},
		"taking stops":      {func(w io.Writer) error { _, err := w.Write(make([]byte, 1<<20)); return err }, func(io.Reader) error { return full }, full},
		"giving fails last": {func(w io.Writer) error { _, _ = io.WriteString(w, "x"); return stop }, func(r io.Reader) error { _, err := io.ReadAll(r); return err }, stop},
	} {
		if err := Pipe(tc.give, tc.take); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
