// SPDX-License-Identifier: AGPL-3.0-only

// Package attackfilter is what the edge and ik-filter tell each other (ADR-0040, decision
// 8): the edge shows it a request, and it says whether that looks like an attack. The rules
// themselves are in package filter, which the edge does not have.
package attackfilter

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	// Socket is where ik-filter listens. systemd makes it and starts ik-filter with the
	// first question.
	Socket = "/run/innkeeper-filter.sock"
	// MaxBody is how much of a request's body is looked at.
	MaxBody = 16 << 10
	// maxAnswer bounds what the edge reads of an answer.
	maxAnswer = 64 << 10
	// timeout is for a question that waited for its place, and more.
	timeout = 15 * time.Second
	idle    = 16
)

// Question is a request as the edge has it.
type Question struct {
	// Site is the site's ID, and Project whose places in the filter it takes.
	Site    string `json:"site"`
	Project string `json:"project"`
	// Refuse says that the site refuses attacks; otherwise it only tells of them.
	Refuse bool `json:"refuse,omitempty"`
	// WordPress says that the site is one: what editors do in it is no attack.
	WordPress  bool        `json:"wordpress,omitempty"`
	Exceptions []Exception `json:"exceptions,omitempty"`

	From   string `json:"from"`
	Method string `json:"method"`
	// URI is the path and the query as the browser sent them.
	URI   string `json:"uri"`
	Proto string `json:"proto"`
	Host  string `json:"host"`
	Head  []Line `json:"head,omitempty"`
	// Body is its beginning, and Length what it says it has, or -1.
	Body   []byte `json:"body,omitempty"`
	Length int64  `json:"length"`
}

// Line is one of a request's headers.
type Line struct {
	Name  string `json:"n"`
	Value string `json:"v"`
}

// Exception is a rule that does not hold at a path of a site.
type Exception struct {
	Rule int    `json:"rule"`
	Path string `json:"path"`
}

// Answer is what the filter makes of it.
type Answer struct {
	// Attack says that it looks like one.
	Attack bool `json:"attack,omitempty"`
	// Busy says that the project has too many questions waiting.
	Busy bool `json:"busy,omitempty"`
}

// ErrNotThere means that the filter does not run.
var ErrNotThere = errors.New("ik-filter does not answer")

// Client asks the filter.
type Client struct {
	socket string

	mu   sync.Mutex
	free []*conn
}

type conn struct {
	net.Conn
	r *bufio.Reader
}

// NewClient returns a client for the filter at a socket.
func NewClient(socket string) *Client { return &Client{socket: socket} }

// Ask shows the filter a request.
func (c *Client) Ask(ctx context.Context, q *Question) (Answer, error) {
	b, err := json.Marshal(q)
	if err != nil {
		return Answer{}, err
	}
	b = append(b, '\n')
	// A connection that was kept may have ended with the program at its other end.
	for try := 0; ; try++ {
		k, kept, err := c.conn(ctx)
		if err != nil {
			return Answer{}, fmt.Errorf("%w: %w", ErrNotThere, err)
		}
		a, err := k.ask(ctx, b)
		if err == nil {
			c.keep(k)
			return a, nil
		}
		_ = k.Close()
		if !kept || ctx.Err() != nil {
			return Answer{}, fmt.Errorf("%w: %w", ErrNotThere, err)
		}
	}
}

func (c *Client) conn(ctx context.Context) (*conn, bool, error) {
	c.mu.Lock()
	if n := len(c.free); n > 0 {
		k := c.free[n-1]
		c.free = c.free[:n-1]
		c.mu.Unlock()
		return k, true, nil
	}
	c.mu.Unlock()
	d := net.Dialer{Timeout: time.Second}
	k, err := d.DialContext(ctx, "unix", c.socket)
	if err != nil {
		return nil, false, err
	}
	return &conn{Conn: k, r: bufio.NewReader(k)}, false, nil
}

func (c *Client) keep(k *conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.free) >= idle {
		_ = k.Close()
		return
	}
	c.free = append(c.free, k)
}

func (k *conn) ask(ctx context.Context, question []byte) (Answer, error) {
	end := time.Now().Add(timeout)
	if err := k.SetDeadline(end); err != nil {
		return Answer{}, err
	}
	stop := context.AfterFunc(ctx, func() { _ = k.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	if _, err := k.Write(question); err != nil {
		return Answer{}, err
	}
	line, err := ReadLine(k.r, maxAnswer)
	if err != nil {
		return Answer{}, err
	}
	var a Answer
	err = json.Unmarshal(line, &a)
	return a, err
}

// ReadLine reads a line of at most some bytes.
func ReadLine(r *bufio.Reader, most int) ([]byte, error) {
	var out []byte
	for {
		part, err := r.ReadSlice('\n')
		out = append(out, part...)
		switch {
		case len(out) > most:
			return nil, errors.New("the line is too long")
		case err == nil:
			return out, nil
		case errors.Is(err, bufio.ErrBufferFull):
		case errors.Is(err, io.EOF) && len(out) > 0:
			return nil, io.ErrUnexpectedEOF
		default:
			return nil, err
		}
	}
}
