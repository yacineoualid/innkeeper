// SPDX-License-Identifier: AGPL-3.0-only

package dump

import (
	"bytes"
	"context"
	"errors"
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
