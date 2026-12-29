// SPDX-License-Identifier: AGPL-3.0-only

// Package archives reads the archives of accounts of other servers, where a hole in the
// reading does no harm (ADR-0066, decision 16). Whoever wrote one may be a stranger. So a
// program of its own reads it, which sees that archive and nothing else, and has nobody to
// talk to. It hands on a list of what is there, or plain rows: an entry's name, and its
// bytes. The agent never reads the archive's own form.
package archives

import (
	"archive/tar"
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
)

// A row is one byte that says what it is, four with its length, and so many bytes.
const (
	rowEntry    = 'e' // an entry: see entryRow
	rowData     = 'd' // a part of the content of the entry before it
	rowAt       = 'p' // how much of the archive was read
	rowManifest = 'm' // a part of the manifest, as JSON
	rowContents = 'c' // a part of the contents, as JSON
	rowProblem  = 'x' // why it cannot be taken; the last one
	rowEnd      = 'z' // all is there; the last one
)

// maxRow is the longest row.
const maxRow = 256 << 10

// place is what all names begin with. The reader of the rows takes it for the folder that an
// archive has at its top, whatever is in there.
const place = "account-"

// entryHead is how long an entry's row is without its names.
const entryHead = 1 + 4 + 8 + 8 + 4

// rows writes rows. How far the reading is comes from beside.
type rows struct {
	mu sync.Mutex
	w  *bufio.Writer
}

func newRows(w io.Writer) *rows { return &rows{w: bufio.NewWriterSize(w, 128<<10)} }

// problem writes why an archive cannot be taken.
func (r *rows) problem(err error) error {
	text := err.Error()
	return r.put(rowProblem, []byte{kindOf(err)}, []byte(text[:min(len(text), 4<<10)]))
}

func (r *rows) put(kind byte, parts ...[]byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	if n > maxRow {
		return fmt.Errorf("%w: a name is %d bytes long", cpmove.ErrUnsafe, n)
	}
	var head [5]byte
	head[0] = kind
	binary.BigEndian.PutUint32(head[1:], uint32(n)) //nolint:gosec // see above
	if _, err := r.w.Write(head[:]); err != nil {
		return err
	}
	for _, p := range parts {
		if _, err := r.w.Write(p); err != nil {
			return err
		}
	}
	return nil
}

func (r *rows) flush() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.w.Flush()
}

// chunks writes what it gets as rows of one kind.
type chunks struct {
	r    *rows
	kind byte
}

func (c chunks) Write(p []byte) (int, error) {
	for n := 0; n < len(p); {
		part := p[n:min(len(p), n+maxRow)]
		if err := c.r.put(c.kind, part); err != nil {
			return n, err
		}
		n += len(part)
	}
	return len(p), nil
}

// Modes of reading.
const (
	// ModeLook gives the list of what is there, and what an import needs besides.
	ModeLook = "look"
	// ModeEntries gives all entries.
	ModeEntries = "entries"
)

// write reads an archive and writes rows.
func write(w io.Writer, mode string, a *cpmove.Archive, lim cpmove.Limits) error {
	r := newRows(w)
	at := func() error {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(a.Position())) //nolint:gosec // never negative
		return errors.Join(r.put(rowAt, n[:]), r.flush())
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				if at() != nil {
					return // whoever reads the rows is gone, which the others notice, too
				}
			}
		}
	})
	var err error
	switch mode {
	case ModeLook:
		err = writeLook(r, a, lim)
	case ModeEntries:
		err = writeEntries(r, a, lim)
	default:
		err = errors.New("this reads in no such way")
	}
	close(done)
	wg.Wait()
	if err != nil {
		return errors.Join(r.problem(err), r.flush())
	}
	return errors.Join(at(), r.put(rowEnd), r.flush())
}

func writeLook(r *rows, a *cpmove.Archive, lim cpmove.Limits) error {
	manifest, contents, err := a.ReadAll(lim)
	if err != nil {
		return err
	}
	return errors.Join(json.NewEncoder(chunks{r, rowManifest}).Encode(manifest), json.NewEncoder(chunks{r, rowContents}).Encode(contents))
}

func writeEntries(r *rows, a *cpmove.Archive, lim cpmove.Limits) error {
	if err := r.put(rowEntry, entryRow(&tar.Header{Typeflag: tar.TypeDir, Mode: 0o755}, place, "")); err != nil {
		return err
	}
	buf := make([]byte, 64<<10)
	return a.Walk(lim, func(rel string, h *tar.Header, in io.Reader) error {
		link := h.Linkname
		if h.Typeflag == tar.TypeLink {
			link = place + "/" + link
		}
		if err := r.put(rowEntry, entryRow(h, place+"/"+rel, link)); err != nil || in == nil {
			return err
		}
		n, err := io.CopyBuffer(struct{ io.Writer }{chunks{r, rowData}}, struct{ io.Reader }{in}, buf)
		if err == nil && n != h.Size {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			return fmt.Errorf("%w: reading %s: %w", cpmove.ErrFormat, strings.ToValidUTF8(rel, "?"), err)
		}
		return nil
	})
}

// entryRow has what is needed of an entry. Its owner is not among that.
func entryRow(h *tar.Header, name, link string) []byte {
	b := make([]byte, entryHead, entryHead+len(name)+len(link))
	b[0] = h.Typeflag
	if h.Typeflag == 0 || h.Typeflag == tar.TypeGNUSparse {
		b[0] = tar.TypeReg
	}
	binary.BigEndian.PutUint32(b[1:], uint32(h.Mode&0o7777))     //nolint:gosec // see the mask
	binary.BigEndian.PutUint64(b[5:], uint64(h.Size))            //nolint:gosec // read back in the same way
	binary.BigEndian.PutUint64(b[13:], uint64(h.ModTime.Unix())) //nolint:gosec // as above
	binary.BigEndian.PutUint32(b[21:], uint32(len(name)))        //nolint:gosec // put bounds the row
	return append(append(b, name...), link...)
}

// Problems keep their kind on the way.
const (
	kindOther = iota
	kindFormat
	kindUnsafe
	kindLimit
)

func kindOf(err error) byte {
	switch {
	case errors.Is(err, cpmove.ErrUnsafe):
		return kindUnsafe
	case errors.Is(err, cpmove.ErrLimit):
		return kindLimit
	case errors.Is(err, cpmove.ErrFormat):
		return kindFormat
	}
	return kindOther
}

// problem is one that the reading found. Its text has all there is to say.
type problem struct {
	text string
	is   error
}

func (p *problem) Error() string { return p.text }
func (p *problem) Unwrap() error { return p.is }

func problemOf(row []byte) error {
	if len(row) < 2 {
		return errRows
	}
	p := &problem{text: strings.ToValidUTF8(string(row[1:]), "?")}
	switch row[0] {
	case kindFormat:
		p.is = cpmove.ErrFormat
	case kindUnsafe:
		p.is = cpmove.ErrUnsafe
	case kindLimit:
		p.is = cpmove.ErrLimit
	}
	return p
}

// errRows is what no reading of ours writes.
var errRows = errors.New("what the reading of the archive wrote makes no sense")

// reading reads rows. It is a cpmove.Source for those of ModeEntries.
type reading struct {
	r    *bufio.Reader
	at   *atomic.Int64
	row  []byte
	left int64 // of the entry's content
	data []byte
	over error
}

func newReading(r io.Reader, at *atomic.Int64) *reading {
	return &reading{r: bufio.NewReaderSize(r, 128<<10), at: at}
}

// next returns the next row that is not about how far it is. Its bytes are there until the
// one after it. At the end, it is io.EOF, and a problem is an error.
func (g *reading) next() (byte, []byte, error) {
	if g.over != nil {
		return 0, nil, g.over
	}
	fail := func(err error) (byte, []byte, error) {
		g.over = err
		return 0, nil, err
	}
	for {
		var head [5]byte
		if _, err := io.ReadFull(g.r, head[:]); err != nil {
			return fail(brokeOff(err))
		}
		n := binary.BigEndian.Uint32(head[1:])
		if n > maxRow {
			return fail(errRows)
		}
		if cap(g.row) < int(n) {
			g.row = make([]byte, n)
		}
		g.row = g.row[:n]
		if _, err := io.ReadFull(g.r, g.row); err != nil {
			return fail(brokeOff(err))
		}
		switch head[0] {
		case rowAt:
			if n != 8 {
				return fail(errRows)
			}
			g.at.Store(int64(binary.BigEndian.Uint64(g.row))) //nolint:gosec // a number for people
		case rowEnd:
			return fail(io.EOF)
		case rowProblem:
			return fail(problemOf(g.row))
		default:
			return head[0], g.row, nil
		}
	}
}

// errBroke is that the reading ended before it said so.
var errBroke = errors.New("reading the archive broke off: it takes more memory or time than an archive may")

func brokeOff(err error) error {
	if ended := (*endedError)(nil); errors.As(err, &ended) {
		return ended.error
	}
	return errBroke
}

// Next implements cpmove.Source.
func (g *reading) Next() (*tar.Header, error) {
	for g.skip(); g.left > 0; g.skip() {
		if err := g.more(); err != nil {
			return nil, err
		}
	}
	kind, row, err := g.next()
	if err != nil {
		return nil, err
	}
	if kind != rowEntry || len(row) < entryHead {
		return nil, g.ends(errRows)
	}
	names := row[entryHead:]
	n := binary.BigEndian.Uint32(row[21:])
	if uint64(n) > uint64(len(names)) {
		return nil, g.ends(errRows)
	}
	h := &tar.Header{
		Typeflag: row[0], Mode: int64(binary.BigEndian.Uint32(row[1:]) & 0o7777), Size: int64(binary.BigEndian.Uint64(row[5:])), //nolint:gosec // looked at below
		ModTime: time.Unix(int64(binary.BigEndian.Uint64(row[13:])), 0), Name: string(names[:n]), Linkname: string(names[n:]), //nolint:gosec // any time will do
	}
	switch h.Typeflag {
	case tar.TypeReg:
		if h.Size < 0 {
			return nil, g.ends(errRows)
		}
		g.left = h.Size
	case tar.TypeDir, tar.TypeSymlink, tar.TypeLink, tar.TypeChar, tar.TypeBlock, tar.TypeFifo:
		h.Size = 0
	default:
		return nil, g.ends(errRows)
	}
	return h, nil
}

// skip leaves the rest of what is there of the content.
func (g *reading) skip() {
	g.left -= int64(len(g.data))
	g.data = nil
}

func (g *reading) ends(err error) error {
	g.over = err
	return err
}

// more gets the next part of the entry's content.
func (g *reading) more() error {
	kind, row, err := g.next()
	if errors.Is(err, io.EOF) || err == nil && (kind != rowData || len(row) == 0 || int64(len(row)) > g.left) {
		return g.ends(errRows)
	}
	g.data = row
	return err
}

// Read reads the content of the entry.
func (g *reading) Read(p []byte) (int, error) {
	if len(g.data) == 0 {
		if g.left == 0 {
			return 0, io.EOF
		}
		if err := g.more(); err != nil {
			return 0, err
		}
	}
	n := copy(p, g.data)
	g.data = g.data[n:]
	g.left -= int64(n)
	return n, nil
}
