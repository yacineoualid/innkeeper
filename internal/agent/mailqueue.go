// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
)

// queueKept is for how long a message can wait in Postfix's queue, and a little more.
const queueKept = 6 * 24 * time.Hour

// waiting is a message in Postfix's queue.
type waiting struct {
	ID   string `json:"queue_id"`
	Name string `json:"queue_name"` // "hold" for one that is held back
	// Arrived is when, in seconds since 1970.
	Arrived    int64  `json:"arrival_time"`
	Size       uint64 `json:"message_size"`
	Sender     string `json:"sender"`
	Recipients []struct {
		Address string `json:"address"`
		Why     string `json:"delay_reason"`
	} `json:"recipients"`
}

// mailQueue is what Postfix still has to bring to others.
type mailQueue interface {
	// List returns what is in it.
	List(ctx context.Context) ([]waiting, error)
	// Sent returns who sent which message in the last days, by its ID in the queue: a
	// mailbox's address, or a project's name.
	Sent(ctx context.Context) (map[string]string, error)
	// Hold holds messages back, Release lets them go on, and Delete deletes them.
	Hold(ctx context.Context, ids []string) error
	Release(ctx context.Context, ids []string) error
	Delete(ctx context.Context, ids []string) error
	// Try has messages tried at once.
	Try(ctx context.Context, ids []string) error
}

// postfixQueue is that of the node's Postfix.
type postfixQueue struct{}

func (postfixQueue) List(ctx context.Context) ([]waiting, error) {
	out, err := output(ctx, "postqueue", "-j")
	if err != nil {
		return nil, fmt.Errorf("read the mail queue: %w", err)
	}
	return readQueue(out)
}

// readQueue reads the output of postqueue -j: a JSON object on each line.
func readQueue(text string) ([]waiting, error) {
	var list []waiting
	for line := range strings.Lines(text) {
		var w waiting
		if strings.TrimSpace(line) == "" {
			continue
		}
		if err := json.Unmarshal([]byte(line), &w); err != nil {
			return nil, fmt.Errorf("read the mail queue: %w", err)
		}
		list = append(list, w)
	}
	return list, nil
}

func (postfixQueue) Sent(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	err := readJournal(ctx, []string{
		"--unit=innkeeper-mail.service", "--since=-" + fmt.Sprint(int(queueKept.Seconds())) + "s", "--quiet", "--no-pager", "--output=json", "--output-fields=MESSAGE",
	}, func(r io.Reader) error {
		return readMessages(r, func(m string) {
			if o, ok := readOwn(m); ok && o.Msg == goesOut && o.Message != "" {
				out[o.Message] = o.sender()
			}
		})
	})
	return out, err
}

// super has postsuper do something with messages, whose IDs it reads from its input.
func super(ctx context.Context, what string, ids []string) error {
	var good []string
	for _, id := range ids {
		if id != "" && strings.Trim(id, queueLetters) == "" {
			good = append(good, id)
		}
	}
	// A few at once, so that no list is too long for a command.
	const atOnce = 500
	for len(good) > 0 {
		n := min(len(good), atOnce)
		var args []string
		for _, id := range good[:n] {
			args = append(args, what, id)
		}
		if err := (webstack.ExecRunner{}).Run(ctx, nil, "postsuper", args...); err != nil {
			return err
		}
		good = good[n:]
	}
	return nil
}

// queueLetters are those of Postfix's IDs of messages.
const queueLetters = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func (postfixQueue) Try(ctx context.Context, ids []string) error {
	for _, id := range ids {
		if id == "" || strings.Trim(id, queueLetters) != "" {
			continue
		}
		if err := (webstack.ExecRunner{}).Run(ctx, nil, "postqueue", "-i", id); err != nil {
			return err
		}
	}
	return nil
}

func (postfixQueue) Hold(ctx context.Context, ids []string) error { return super(ctx, "-h", ids) }

func (postfixQueue) Release(ctx context.Context, ids []string) error { return super(ctx, "-H", ids) }

func (postfixQueue) Delete(ctx context.Context, ids []string) error { return super(ctx, "-d", ids) }

// What ik-mail says, as far as the agent reads it.
const (
	goesOut = "a message goes out"
	waits   = "a sender has to wait"
)

type ownMessage struct {
	Msg     string `json:"msg"`
	Message string `json:"message"`
	Mailbox string `json:"mailbox"`
	Project string `json:"project"`
	Client  string `json:"client"`
	// Elsewhere is how many of its recipients are on other servers.
	Elsewhere uint32 `json:"elsewhere"`
	Score     int    `json:"score"`
	Signs     string `json:"signs"`
	// From, To and Said are of a message that it did not take.
	From string `json:"from"`
	To   string `json:"to"`
	Said string `json:"said"`
}

func (o ownMessage) sender() string {
	if o.Mailbox != "" {
		return o.Mailbox
	}
	return o.Project
}

func readOwn(m string) (ownMessage, bool) {
	var o ownMessage
	if !strings.HasPrefix(m, "{") || json.Unmarshal([]byte(m), &o) != nil {
		return o, false
	}
	return o, true
}
