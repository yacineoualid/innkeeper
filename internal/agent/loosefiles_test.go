// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/filecheck"
)

func TestLooseFiles(t *testing.T) {
	c, _, _, _ := aCheck(t)
	c.clamav = &filecheck.ClamAV{}
	went := make(chan struct{})
	fails := ""
	l := &looseFiles{checks: c, log: c.log}
	c.loose = l
	// ClamAV, which knows one virus.
	l.start = func(context.Context) error {
		<-went
		if fails == "start" {
			return errors.New("no memory left")
		}
		var log strings.Builder
		all, err := os.ReadDir(l.dir("in"))
		if err != nil {
			return err
		}
		read := 0
		for _, f := range all {
			b, err := os.ReadFile(l.dir("in", f.Name()))
			if err != nil {
				return err
			}
			if len(b) == 0 {
				continue
			}
			read++
			if strings.Contains(string(b), "EICAR") {
				fmt.Fprintf(&log, "/files/%s: Eicar-Test-Signature FOUND\n", f.Name())
			}
		}
		if fails == "read" {
			read--
		}
		fmt.Fprintf(&log, "Scanned files: %d\n", read)
		return os.WriteFile(l.dir("out", "clamav.log"), []byte(log.String()), 0o600)
	}
	accts := &accounts{checks: c}
	ask := func(r *agentv1.CheckFilesRequest) (*agentv1.CheckFilesResponse, string) {
		t.Helper()
		resp, ok := accts.answer(t.Context(), &agentv1.AgentRequest{Body: &agentv1.AgentRequest_CheckFiles{CheckFiles: r}})
		if !ok {
			t.Fatal("nobody answers")
		}
		return resp.GetCheckFiles(), resp.GetError().GetMessage()
	}
	add := func(id string, file uint32, content string) string {
		_, problem := ask(&agentv1.CheckFilesRequest{LookId: id, Step: &agentv1.CheckFilesRequest_Add{Add: &agentv1.FilePart{File: file, Content: []byte(content)}}})
		return problem
	}
	run := func(id string) (*agentv1.CheckFilesResponse, string) {
		return ask(&agentv1.CheckFilesRequest{LookId: id, Step: &agentv1.CheckFilesRequest_Run{Run: true}})
	}
	read := func(id string) (*agentv1.CheckFilesResponse, string) {
		return ask(&agentv1.CheckFilesRequest{LookId: id, Step: &agentv1.CheckFilesRequest_Read{Read: true}})
	}
	ends := func(id string) *agentv1.CheckFilesResponse {
		t.Helper()
		for range 500 {
			if r, problem := read(id); problem != "" || !r.GetRunning() {
				if problem != "" {
					t.Fatal(problem)
				}
				return r
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("it does not end")
		return nil
	}

	if _, problem := run("one"); !strings.Contains(problem, "not there") {
		t.Errorf("a look that has not begun: %q", problem)
	}
	// In parts, and nobody else reads them.
	for _, p := range []struct {
		file    uint32
		content string
	}{{0, "words"}, {1, "X5O!P%@AP EIC"}, {1, "AR-STANDARD"}, {2, ""}} {
		if problem := add("one", p.file, p.content); problem != "" {
			t.Fatal(problem)
		}
	}
	for name, want := range map[string]os.FileMode{"": 0o710, "in": 0o750, "in/1": 0o640, "out": 0o770} {
		if fi, err := os.Stat(l.dir(name)); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%q has %v, %v", name, fi.Mode(), err)
		}
	}
	if r, problem := run("one"); problem != "" || !r.GetRunning() {
		t.Fatalf("it runs: %v, %q", r, problem)
	}
	if problem := add("two", 0, "x"); !strings.Contains(problem, "other files now") {
		t.Errorf("another look meanwhile: %q", problem)
	}
	close(went)
	if r := ends("one"); len(r.GetFound()) != 1 || r.GetFound()[0].GetFile() != 1 || r.GetFound()[0].GetName() != "Eicar-Test-Signature" || r.GetProblem() != "" {
		t.Errorf("it found %v", r)
	}
	if _, err := os.Stat(l.dir()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the files are there still: %v", err)
	}

	// Files that ClamAV did not read are not clean.
	for id, want := range map[string]string{"read": "has read 0 of 1 files", "start": "no memory left"} {
		fails = id
		if problem := add(id, 0, "EICAR"); problem != "" {
			t.Fatal(problem)
		}
		if _, problem := run(id); problem != "" {
			t.Fatal(problem)
		}
		if r := ends(id); !strings.Contains(r.GetProblem(), want) || len(r.GetFound()) != 0 {
			t.Errorf("%s: %v", id, r)
		}
	}

	// It has an end, and is only there with ClamAV.
	if _, problem := run("three"); problem == "" {
		t.Error("a look at nothing runs")
	}
	if problem := add("three", 0, strings.Repeat("x", mostLooseBytes)); problem != "" {
		t.Fatal(problem)
	}
	if problem := add("three", 0, "x"); !strings.Contains(problem, "too much") {
		t.Errorf("too large: %q", problem)
	}
	for i := range mostLoose {
		if problem := add("four", uint32(i), ""); problem != "" { //nolint:gosec // small
			t.Fatal(problem)
		}
	}
	if problem := add("four", mostLoose, ""); !strings.Contains(problem, "too much") {
		t.Errorf("too many: %q", problem)
	}
	if _, err := os.Stat(filepath.Join(l.dir("in"), "0")); err != nil {
		t.Error(err)
	}
	c.useClamAV(nil)
	if problem := add("five", 0, "x"); !strings.Contains(problem, "not on this server") {
		t.Errorf("without ClamAV: %q", problem)
	}
}
