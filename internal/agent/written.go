// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// Whoever goes back to an old server wants to know what was written here since the switch, as
// that stays here (ADR-0064, decision 25).

// newerFile is one that was written at a time, in seconds, by its path from the home.
type newerFile struct {
	at   int64
	name string
}

// writtenCount counts what is new in projects.
type writtenCount struct {
	// files lists the files of a project that are newer, as its own user in its cage.
	files func(ctx context.Context, uid uint32, acct string, since time.Time, each func(newerFile) error) error
	// messages counts those of a mailbox that are newer; nil without a mail server.
	messages  func(project, box string, since time.Time) (uint64, error)
	databases *databases
	factsOf   func(acct string) (uid uint32, ok bool)
	live      func(project, id string) bool
}

const (
	maxWrittenFiles = 1_000_000
	writtenExamples = 5
	countingTimeout = 25 * time.Second
)

func filesInCage(sd Systemd) func(ctx context.Context, uid uint32, acct string, since time.Time, each func(newerFile) error) error {
	return func(ctx context.Context, uid uint32, acct string, since time.Time, each func(newerFile) error) error {
		//nolint:contextcheck // it is stopped when ctx ends
		sh := inCage(sd, uid, "innkeeper-count-"+randomHex(6), "TERM=dumb", append([]string{"--"}, newerFiles(account.Home(acct), since)...)...)
		defer sh.stop()
		return runUnpack(ctx, sh, nil, &newerList{each: each})
	}
}

func newerFiles(home string, since time.Time) []string {
	return []string{"find", home, "-xdev", "-path", home + "/" + ownStorage, "-prune", "-o", "-type", "f", "-newermt", "@" + strconv.FormatInt(since.Unix(), 10), "-printf", `%Ts %P\0`}
}

// newerList reads what newerFiles writes, and calls each with every file.
type newerList struct {
	each func(newerFile) error
	part []byte
}

const maxPiece = 8 << 10

func (p *newerList) Write(b []byte) (int, error) {
	n := len(b)
	for {
		i := bytes.IndexByte(b, 0)
		if i < 0 {
			if len(p.part)+len(b) > maxPiece {
				return 0, errors.New("a path is too long")
			}
			p.part = append(p.part, b...)
			return n, nil
		}
		text, name, _ := strings.Cut(string(append(p.part, b[:i]...)), " ")
		p.part, b = p.part[:0], b[i+1:]
		at, err := strconv.ParseInt(text, 10, 64)
		if err != nil || name == "" {
			return 0, errors.New("the list of files cannot be read")
		}
		if err := p.each(newerFile{at, name}); err != nil {
			return 0, err
		}
	}
}

func (w *writtenCount) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	q := req.GetCountWritten()
	if q == nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, countingTimeout)
	defer cancel()
	uid, ok := w.factsOf(q.GetAccount())
	if account.CheckName(q.GetAccount()) != nil || !ok {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "the project is not on this server"), true
	}
	out, err := w.count(ctx, uid, q)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err)), true
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_CountWritten{CountWritten: out}}, true
}

func (w *writtenCount) count(ctx context.Context, uid uint32, q *agentv1.CountWrittenRequest) (*agentv1.CountWrittenResponse, error) {
	out, since := &agentv1.CountWrittenResponse{}, time.Unix(q.GetSinceUnix(), 0)
	var latest []newerFile
	err := w.files(ctx, uid, q.GetAccount(), since, func(f newerFile) error {
		if out.Files++; out.GetFiles() > maxWrittenFiles {
			return errors.New("there are more new files than can be counted")
		}
		if len(latest) == writtenExamples && f.at <= latest[len(latest)-1].at {
			return nil
		}
		latest = append(latest, f)
		slices.SortStableFunc(latest, func(a, b newerFile) int { return int(b.at - a.at) })
		latest = latest[:min(len(latest), writtenExamples)]
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("the project's files could not be counted: %w", err)
	}
	for _, f := range latest {
		out.Examples = append(out.Examples, printableName(f.name))
	}
	if e, ok := w.databases.engines[database.MariaDB].(interface {
		Written(ctx context.Context, names []string, since time.Time) ([]string, error)
	}); ok {
		if names := w.databases.accountDatabases(q.GetAccount())[database.MariaDB]; len(names) > 0 {
			if out.Databases, err = e.Written(ctx, names, since); err != nil {
				return nil, fmt.Errorf("the databases could not be asked: %w", err)
			}
		}
	}
	for _, id := range q.GetMailboxes() {
		n := uint64(0)
		if w.messages != nil && w.live(q.GetAccount(), id) {
			if n, err = w.messages(q.GetAccount(), id, since); err != nil {
				return nil, fmt.Errorf("the messages could not be counted: %w", err)
			}
		}
		out.Messages = append(out.Messages, n)
	}
	return out, nil
}
