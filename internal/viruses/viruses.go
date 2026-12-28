// SPDX-License-Identifier: AGPL-3.0-only

// Package viruses has ClamAV on one of the servers look at files that are in no project (ADR-0054,
// decision 20). It is there where somebody has turned it on (ADR-0041, decision 6).
package viruses

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// aPart is how much of a file goes in one message. An agent takes 4 MiB.
	aPart = 3 << 20
	// lookFor is how long a look may take. Its signatures alone take half a minute to load.
	lookFor = 12 * time.Minute
)

// ErrNobody says that no server looks for viruses.
var ErrNobody = errors.New("no server looks for viruses")

// Looker asks the servers.
type Looker struct {
	// Ask sends a request to a server's agent.
	Ask func(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (*agentv1.AgentResponse, error)
	// Every is how often it asks whether a look has ended.
	Every time.Duration
}

// There reports whether a server looks for viruses.
func (l *Looker) There(ctx context.Context, q *db.Queries) (bool, error) {
	nodes, err := q.NodesThatLookForViruses(ctx)
	return len(nodes) > 0, err
}

// Look returns what ClamAV found in each file. That is empty for one in which it found nothing.
func (l *Looker) Look(ctx context.Context, q *db.Queries, files [][]byte) ([]string, error) {
	nodes, err := q.NodesThatLookForViruses(ctx)
	if err != nil {
		return nil, err
	}
	err = ErrNobody
	for _, n := range nodes {
		var found []string
		if found, err = l.at(ctx, n, files); err == nil || ctx.Err() != nil {
			return found, err
		}
	}
	return nil, err
}

func (l *Looker) at(ctx context.Context, node uuid.UUID, files [][]byte) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, lookFor)
	defer cancel()
	id := uuid.NewString()
	ask := func(r *agentv1.CheckFilesRequest) (*agentv1.CheckFilesResponse, error) {
		r.LookId = id
		resp, err := l.Ask(ctx, node, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_CheckFiles{CheckFiles: r}}, 0)
		if err != nil {
			return nil, err
		}
		if e := resp.GetError(); e != nil {
			return nil, errors.New(e.GetMessage())
		}
		return resp.GetCheckFiles(), nil
	}
	for i, f := range files {
		for first := true; first || len(f) > 0; first = false {
			n := min(len(f), aPart)
			if _, err := ask(&agentv1.CheckFilesRequest{Step: &agentv1.CheckFilesRequest_Add{Add: &agentv1.FilePart{File: uint32(i), Content: f[:n]}}}); err != nil { //nolint:gosec // few
				return nil, err
			}
			f = f[n:]
		}
	}
	r, err := ask(&agentv1.CheckFilesRequest{Step: &agentv1.CheckFilesRequest_Run{Run: true}})
	for err == nil && r.GetRunning() {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(l.Every):
		}
		r, err = ask(&agentv1.CheckFilesRequest{Step: &agentv1.CheckFilesRequest_Read{Read: true}})
	}
	if err != nil {
		return nil, err
	}
	if p := r.GetProblem(); p != "" {
		return nil, errors.New(p)
	}
	out := make([]string, len(files))
	for _, v := range r.GetFound() {
		if int(v.GetFile()) >= len(out) || v.GetName() == "" {
			return nil, fmt.Errorf("the server names file %d of %d", v.GetFile(), len(out))
		}
		out[v.GetFile()] = v.GetName()
	}
	return out, nil
}
