// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
)

// Kept is what stays of a dump.
type Kept struct {
	Book     *whmcs.Book
	Findings *whmcs.Findings
}

const (
	// ReadCommand is the command of the control plane that reads a dump, in a process of its own.
	ReadCommand = "read-old-billing"
	// mostUnpacked is how much of a dump is read at most, unpacked.
	mostUnpacked = 64 << 30
	// mostKept is what can be kept of it, compressed.
	mostKept = 64 << 20
	// The process that reads has this much memory and time.
	readMemory  = 2 << 30
	readSeconds = 20 * 60
)

// errOversize says that a dump unpacks to more than anybody has.
var errOversize = errors.New("the dump unpacks to more than 64 GB")

// Read reads the dump of a database, and writes what is kept of it, compressed.
func Read(name string, out io.Writer) error {
	in, err := whmcs.Open(name)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	b, err := whmcs.ReadBook(&bounded{in, mostUnpacked})
	if err != nil {
		return err
	}
	f := b.Find()
	b.Settle(f)
	z := gzip.NewWriter(out)
	if err := json.NewEncoder(z).Encode(Kept{b, f}); err != nil {
		return err
	}
	return z.Close()
}

// bounded is an io.LimitedReader that says when it is over.
type bounded struct {
	r    io.Reader
	left int64
}

func (b *bounded) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, errOversize
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.r.Read(p)
	b.left -= int64(n)
	return n, err
}

// ReadHere is what ReadCommand does: Read, with limits that hold for the whole process. Everybody who was a client
// could write into the database, so whatever the dump does to this process, it does not do to the panel.
func ReadHere(name string, stdout, stderr io.Writer) int {
	for what, most := range map[int]uint64{syscall.RLIMIT_DATA: readMemory, syscall.RLIMIT_CPU: readSeconds, syscall.RLIMIT_CORE: 0, syscall.RLIMIT_FSIZE: 0} {
		if err := syscall.Setrlimit(what, &syscall.Rlimit{Cur: most, Max: most}); err != nil {
			fmt.Fprintln(stderr, "innkeeper-core: limit the process that reads:", err)
			return 1
		}
	}
	if err := Read(name, stdout); err != nil {
		if errors.Is(err, whmcs.ErrFormat) || errors.Is(err, whmcs.ErrTooLarge) || errors.Is(err, errOversize) {
			fmt.Fprintln(stderr, err)
			return codeUnreadable
		}
		fmt.Fprintln(stderr, "innkeeper-core: read a dump:", err)
		return 1
	}
	return 0
}

// codeUnreadable is how the process ends if the dump is none, or too large: what it says is for people.
const codeUnreadable = 3

// unreadable is an error with a sentence for whoever uploaded the dump.
type unreadable struct{ why string }

func (u unreadable) Error() string { return u.why }

// ReadApart has another process read a dump: this program itself, with ReadCommand.
func ReadApart(ctx context.Context, name string) ([]byte, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, (readSeconds+60)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, ReadCommand, name) //nolint:gosec // our own program, with a name that we made
	cmd.Env = []string{"GOMAXPROCS=1", "GOMEMLIMIT=1500MiB", "GOTRACEBACK=none"}
	cmd.Dir = "/"
	var said bytes.Buffer
	cmd.Stderr = &tail{&said, 2000}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	kept, err := io.ReadAll(io.LimitReader(out, mostKept+1))
	if len(kept) > mostKept {
		cancel()
		_ = cmd.Wait()
		return nil, unreadable{"what is in this database is more than Innkeeper can keep"}
	}
	if end := cmd.Wait(); end != nil {
		var exit *exec.ExitError
		if errors.As(end, &exit) && exit.ExitCode() == codeUnreadable {
			return nil, unreadable{strings.TrimSpace(said.String())}
		}
		if ctx.Err() == nil && errors.As(end, &exit) {
			// It had not enough memory or time, or a fault of ours.
			return nil, errors.Join(unreadable{"this dump could not be read: it took too much memory or time. Take only the tables that the guide names"}, fmt.Errorf("%w: %s", end, said.String()))
		}
		return nil, errors.Join(end, err)
	}
	return kept, err
}

// tail keeps the first bytes that are written, and drops the rest.
type tail struct {
	w    io.Writer
	left int
}

func (t *tail) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) > t.left {
		p = p[:t.left]
	}
	t.left -= len(p)
	_, err := t.w.Write(p)
	return n, err
}

// unpack turns what is kept into a book again.
func unpack(kept []byte) (*Kept, error) {
	z, err := gzip.NewReader(bytes.NewReader(kept))
	if err != nil {
		return nil, err
	}
	var k Kept
	if err := json.NewDecoder(io.LimitReader(z, 2<<30)).Decode(&k); err != nil {
		return nil, err
	}
	if k.Book == nil || k.Findings == nil || !k.Book.Settled {
		return nil, errors.New("what was kept of a database is not whole")
	}
	return &k, nil
}
