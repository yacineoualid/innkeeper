// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// Rspamd looks at what comes in (ADR-0038). It says how much a message looks like
// spam, and ik-mail what becomes of it.
const (
	// JudgeDir has Rspamd's socket.
	JudgeDir = "/run/rspamd"
	// JudgeSocket is where Rspamd's working process listens.
	JudgeSocket = JudgeDir + "/innkeeper.sock"

	// RefuseFrom is the score from which on a message is refused.
	RefuseFrom = 15
	// JunkFrom is the one from which on it goes into Junk, unless a mailbox has
	// another, and is not passed on to others.
	JunkFrom = 6

	// judgeWithin is how long Rspamd may take, and most how large a message is that
	// it looks at. Spam is small.
	judgeWithin = 10 * time.Second
	most        = 20 << 20
	// inMemory is how much of a message is kept there. The rest goes into a file.
	inMemory = 256 << 10
)

// The headers with which Dovecot sorts a message into its mailbox. Those that a
// stranger wrote are taken out.
const (
	// HeaderSpam has the score as a whole number, and why.
	HeaderSpam = "X-Innkeeper-Spam"
	// HeaderFrom says that the message is from whom it says.
	HeaderFrom = "X-Innkeeper-From"
	ours       = "x-innkeeper-"
	// FromVerified is the value of HeaderFrom.
	FromVerified = "verified"
)

// spool keeps a message until all of it is there.
type spool struct {
	buf  bytes.Buffer
	file *os.File
	size int64
	// over says that it is too large to be looked at. What came is gone then.
	over bool
}

func (s *spool) Write(p []byte) (int, error) {
	if s.over {
		return len(p), nil
	}
	s.size += int64(len(p))
	if s.size > most {
		s.over = true
		s.drop()
		return len(p), nil
	}
	if s.file == nil && s.size > inMemory {
		f, err := os.CreateTemp("", "message-")
		if err != nil {
			return 0, err
		}
		_ = os.Remove(f.Name()) // it goes with whoever has it open
		if _, err := f.Write(s.buf.Bytes()); err != nil {
			_ = f.Close()
			return 0, err
		}
		s.file, s.buf = f, bytes.Buffer{}
	}
	if s.file != nil {
		return s.file.Write(p)
	}
	return s.buf.Write(p)
}

// read returns all of it, from its beginning.
func (s *spool) read() (io.Reader, error) {
	if s.file == nil {
		return bytes.NewReader(s.buf.Bytes()), nil
	}
	_, err := s.file.Seek(0, io.SeekStart)
	return s.file, err
}

func (s *spool) drop() {
	if s.file != nil {
		_ = s.file.Close()
	}
	s.file, s.buf = nil, bytes.Buffer{}
}

// judge asks Rspamd.
type judge struct{ client *http.Client }

func newJudge(socket string) *judge {
	return &judge{client: &http.Client{
		Timeout: judgeWithin,
		Transport: &http.Transport{
			MaxIdleConnsPerHost: 4, IdleConnTimeout: time.Minute,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socket)
			},
		},
	}}
}

// finding is what Rspamd says of a message.
type finding struct {
	Score   float64 `json:"score"`
	Action  string  `json:"action"`
	Error   string  `json:"error"`
	Symbols map[string]struct {
		Score   float64  `json:"score"`
		Options []string `json:"options"`
	} `json:"symbols"`
}

// errNotJudged says that nobody looked at a message.
var errNotJudged = errors.New("no word from Rspamd about it")

func (j *judge) ask(ctx context.Context, path string, head map[string]string, size int64, body io.Reader, into any) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://rspamd"+path, body)
	if err != nil {
		return err
	}
	r.ContentLength = size
	for k, v := range head {
		if v = strings.Map(func(c rune) rune {
			if c < ' ' || c > '~' {
				return -1
			}
			return c
		}, v); v != "" {
			r.Header.Add(k, v)
		}
	}
	resp, err := j.client.Do(r)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusAlreadyReported {
		return nil // it learned this one already
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: %s: %.200s", errNotJudged, resp.Status, b)
	}
	return json.Unmarshal(b, into)
}

// look has a message judged.
func (j *judge) look(ctx context.Context, head map[string]string, size int64, body io.Reader) (finding, error) {
	var f finding
	err := j.ask(ctx, "/checkv2", head, size, body, &f)
	if err == nil && f.Error != "" {
		err = fmt.Errorf("%w: %s", errNotJudged, f.Error)
	}
	return f, err
}

// refuses reports whether a message is clearly spam.
func (f finding) refuses() bool { return f.Score >= RefuseFrom || f.Action == "reject" }

// programs are the names' ends of files that are programs, or run as one when
// somebody opens them.
var programs = map[string]bool{
	"exe": true, "scr": true, "com": true, "pif": true, "cpl": true, "msi": true, "msp": true, "bat": true, "cmd": true, "ps1": true,
	"vbs": true, "vbe": true, "vb": true, "js": true, "jse": true, "wsf": true, "wsh": true, "hta": true, "lnk": true, "jar": true,
	"reg": true, "chm": true, "scf": true, "sct": true, "gadget": true, "jnlp": true, "iso": true, "vhd": true, "vhdx": true,
}

// program returns the end of the name of a program among a message's files, in an
// archive too, or nothing. Rspamd looks into the files, whatever they are called,
// and says "exe", ".pdf.exe" or, of an archive, "pdf!=exe".
func (f finding) program() string {
	for _, s := range []string{"MIME_BAD_EXTENSION", "MIME_DOUBLE_BAD_EXTENSION"} {
		for _, o := range f.Symbols[s].Options {
			if end := strings.ToLower(o[strings.LastIndexAny(o, ".=")+1:]); programs[end] {
				return end
			}
		}
	}
	return ""
}

// whole is the score as a whole number: what is good has 0.
func (f finding) whole() int {
	if f.Action == "reject" && f.Score < RefuseFrom {
		return RefuseFrom
	}
	return int(max(0, min(f.Score, 999)))
}

// why names what weighed most.
func (f finding) why() string {
	names := slices.SortedFunc(maps.Keys(f.Symbols), func(a, b string) int {
		return cmp.Or(cmp.Compare(f.Symbols[b].Score, f.Symbols[a].Score), strings.Compare(a, b))
	})
	names = slices.DeleteFunc(names, func(n string) bool { return f.Symbols[n].Score < 0.1 })
	return strings.Join(names[:min(len(names), 8)], " ")
}

// verified reports whether a message is from the domain that it says it is from: by
// its DMARC, or by a signature or an SPF record of that very domain.
func (f finding) verified(from, sender string) bool {
	_, domain, ok := split(from)
	if !ok {
		return false
	}
	if _, ok := f.Symbols["DMARC_POLICY_ALLOW"]; ok {
		return true
	}
	for _, o := range f.Symbols["R_DKIM_ALLOW"].Options {
		if by, _, _ := strings.Cut(o, ":"); alike(by, domain) {
			return true
		}
	}
	_, by, ok := split(sender)
	_, spf := f.Symbols["R_SPF_ALLOW"]
	return ok && spf && alike(by, domain)
}

// alike reports whether one of two domains is the other, or below it.
func alike(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return a == b && a != "" || strings.HasSuffix(a, "."+b) || strings.HasSuffix(b, "."+a) && strings.Contains(a, ".")
}

// Rule is how a mailbox wants its mail sorted.
type Rule struct {
	// Junk is the score from which on a message goes into Junk; 0 for none.
	Junk int `json:"junk,omitempty"`
	// Allow and Block are senders and domains whose mail always comes in, or never.
	Allow []string `json:"allow,omitempty"`
	Block []string `json:"block,omitempty"`
}

// Names reports whether a list has an address, or its domain.
func Names(list []string, address string) bool {
	name, domain, ok := split(address)
	if !ok {
		return false
	}
	return slices.ContainsFunc(list, func(e string) bool {
		if n, d, ok := strings.Cut(e, "@"); ok {
			return n == name && d == domain
		}
		return domain == e || strings.HasSuffix(domain, "."+e)
	})
}

// learnsADay is how many messages a mailbox can teach in a day, so that nobody
// spoils it for the others.
const learnsADay = 50

// LearnDir has the socket, LearnName, at which Dovecot brings messages that somebody
// moved.
const (
	LearnDir  = "/run/innkeeper-mail"
	LearnName = "learn"
)

// Check says what is wrong with a rule. What it lets through can stand in
// Dovecot's scripts.
func (r Rule) Check() error {
	if r.Junk < 0 || r.Junk > RefuseFrom {
		return fmt.Errorf("spam from %d on cannot go into Junk", r.Junk)
	}
	for _, list := range [][]string{r.Allow, r.Block} {
		if len(list) > post.MaxSenders {
			return errors.New("there are too many senders in a list")
		}
		for _, e := range list {
			if c, err := post.CheckSender(e); err != nil || c != e {
				return fmt.Errorf("%q is no sender", e)
			}
		}
	}
	return nil
}
