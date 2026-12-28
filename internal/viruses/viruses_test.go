// SPDX-License-Identifier: AGPL-3.0-only

package viruses

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

// server plays an agent with ClamAV.
type server struct {
	files  map[uint32][]byte
	parts  int
	waits  int
	answer *agentv1.CheckFilesResponse
	fails  string
}

func (s *server) ask(r *agentv1.CheckFilesRequest) *agentv1.AgentResponse {
	out := &agentv1.CheckFilesResponse{}
	switch {
	case s.fails != "":
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Message: s.fails}}}
	case r.GetAdd() != nil:
		s.parts++
		s.files[r.GetAdd().GetFile()] = append(s.files[r.GetAdd().GetFile()], r.GetAdd().GetContent()...)
	case r.GetRead():
		if s.waits--; s.waits <= 0 {
			out = s.answer
			break
		}
		fallthrough
	case r.GetRun():
		out.Running = true
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_CheckFiles{CheckFiles: out}}
}

func TestLook(t *testing.T) {
	st := storetest.New(t)
	q := st.Queries()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := st.Pool().Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	first, second := uuid.New(), uuid.New()
	servers := map[uuid.UUID]*server{first: {files: map[uint32][]byte{}}, second: {files: map[uint32][]byte{}}}
	l := &Looker{Every: time.Millisecond, Ask: func(_ context.Context, node uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		if s := servers[node]; s != nil {
			return s.ask(req.GetCheckFiles()), nil
		}
		return nil, errors.New("the server is not connected")
	}}
	there := func(want bool) {
		t.Helper()
		if ok, err := l.There(t.Context(), q); err != nil || ok != want {
			t.Errorf("there: %v, %v", ok, err)
		}
	}
	for i, id := range []uuid.UUID{first, second} {
		exec(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts, last_seen_at) VALUES ($1, $2, '{web}', now(), $2, now(), '{}', now() - make_interval(mins => $3))`, id, string(rune('a'+i)), i)
		exec(`INSERT INTO node_objects (node_id, kind, object_id, generation, spec, revision, state) VALUES ($1, 'virus_scanner', $1, 1, '', 1, 'ready')`, id)
	}
	// Without signatures, nobody looks.
	there(false)
	if _, err := l.Look(t.Context(), q, [][]byte{{1}}); !errors.Is(err, ErrNobody) {
		t.Errorf("nobody looks: %v", err)
	}
	exec(`UPDATE node_objects SET report = '\x01'`)
	there(true)

	large := bytes.Repeat([]byte("0123456789"), 700_000)
	files := [][]byte{[]byte("words"), large, nil}
	servers[first].waits, servers[first].answer = 3, &agentv1.CheckFilesResponse{Found: []*agentv1.FoundVirus{{File: 1, Name: "Eicar"}}}
	got, err := l.Look(t.Context(), q, files)
	if err != nil || !slices.Equal(got, []string{"", "Eicar", ""}) {
		t.Errorf("found %q, %v", got, err)
	}
	if s := servers[first]; s.parts != 5 || !bytes.Equal(s.files[1], large) || s.files[2] != nil || len(servers[second].files) != 0 {
		t.Errorf("it came in %d parts", s.parts)
	}

	// If one server cannot, the next one looks. If none can, nobody says that a file is clean.
	servers[first].fails = "ClamAV looks at other files now"
	servers[second].answer = &agentv1.CheckFilesResponse{}
	if got, err = l.Look(t.Context(), q, files[:1]); err != nil || !slices.Equal(got, []string{""}) {
		t.Errorf("the second one: %q, %v", got, err)
	}
	for what, a := range map[string]*agentv1.CheckFilesResponse{
		"has read 0 of 1": {Problem: "ClamAV has read 0 of 1 files"},
		"names file 7":    {Found: []*agentv1.FoundVirus{{File: 7, Name: "x"}}},
	} {
		servers[second].answer = a
		if got, err = l.Look(t.Context(), q, files[:1]); err == nil || !strings.Contains(err.Error(), what) {
			t.Errorf("%s: %q, %v", what, got, err)
		}
	}
	exec(`UPDATE nodes SET removed_at = now() WHERE id = $1`, first)
	exec(`UPDATE node_objects SET deleted = true WHERE node_id = $1`, second)
	there(false)
}
