// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/updates/release"
)

// repository makes a git repository in a temporary folder with this one's
// files for releases, goes there, and returns a function that runs git.
func repository(t *testing.T) func(args ...string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "packaging/release"), 0o750); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile("../previous.sh")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "packaging/release/previous.sh"), script, 0o700); err != nil { //nolint:gosec // it is run
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "packaging/release/oldest"), []byte("0.1.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1", "GIT_AUTHOR_NAME": "Test", "GIT_AUTHOR_EMAIL": "test@example.com",
		"GIT_COMMITTER_NAME": "Test", "GIT_COMMITTER_EMAIL": "test@example.com", "GIT_COMMITTER_DATE": "2026-12-25T23:30:00-02:00",
	} {
		t.Setenv(k, v)
	}
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	git("init", "-q", "-b", "main")
	return git
}

func describe(t *testing.T, args ...string) release.Release {
	t.Helper()
	var out bytes.Buffer
	if err := run(t.Context(), args, &out); err != nil {
		t.Fatal(err)
	}
	r, err := release.Parse(out.Bytes(), strings.TrimPrefix(args[0], "v"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	return r
}

func TestDescribe(t *testing.T) {
	git := repository(t)
	commit := func(message string) { git("commit", "-q", "--allow-empty", "-m", message) }
	commit("feat: first feature")
	git("tag", "v0.1.0")
	commit("fix(core): look at whose project it is\n\nSecurity: a stranger could read <names> & more")
	commit("docs: a guide")
	git("tag", "v0.1.1")
	git("tag", "not-a-release")
	commit("feat(web): a \"new\" page")
	commit("fix: a small thing\n\nSecurity: another one")
	git("tag", "v0.2.0-alpha.1")
	commit("refactor: split the store\n\nBREAKING CHANGE: it moved.")
	commit("fix(agent)!: it is asked in another way")
	commit("test: nobody wants to know")
	commit("Tidy up")
	commit("fix: the last one\n\nSecurity: the\nnewest\n\nCo-Authored-By: somebody <a@example.com>")

	if got, want := describe(t, "v0.1.0"), (release.Release{Version: "0.1.0", Date: "2026-12-26", From: "0.1.0"}); !reflect.DeepEqual(got, want) {
		t.Errorf("the first release: %+v", got)
	}
	one := release.Mended{Version: "0.1.1", Text: "A stranger could read <names> & more"}
	if got, want := describe(t, "v0.1.1"), (release.Release{
		Version: "0.1.1", Date: "2026-12-26", From: "0.1.0",
		Changes: []release.Change{{Kind: release.Fix, Text: "Look at whose project it is"}}, Security: []release.Mended{one},
	}); !reflect.DeepEqual(got, want) {
		t.Errorf("the second release: %+v", got)
	}
	two := release.Mended{Version: "0.2.0-alpha.1", Text: "Another one"}
	last := []release.Change{
		{Kind: release.Breaking, Text: "It is asked in another way"}, {Kind: release.Breaking, Text: "Split the store"}, {Kind: release.Fix, Text: "The last one"},
	}
	// A dry run, for a tag that is not there yet.
	if got, want := describe(t, "v0.2.0-alpha.2", "HEAD"), (release.Release{
		Version: "0.2.0-alpha.2", Date: "2026-12-26", From: "0.1.0", Changes: last,
		Security: []release.Mended{{Version: "0.2.0-alpha.2", Text: "The newest"}, two, one},
	}); !reflect.DeepEqual(got, want) {
		t.Errorf("a pre-release: %+v", got)
	}
	// A stable one counts from the stable one before.
	got := describe(t, "v0.2.0", "HEAD")
	if want := append(last[:2:2], release.Change{Kind: release.Feature, Text: `A "new" page`}, last[2], release.Change{Kind: release.Fix, Text: "A small thing"}); !reflect.DeepEqual(got.Changes, want) {
		t.Errorf("a stable release: %+v", got.Changes)
	}
}

func TestDescribeRefuses(t *testing.T) {
	git := repository(t)
	git("commit", "-q", "--allow-empty", "-m", "feat: first feature")
	for _, args := range [][]string{{}, {"0.1.0", "HEAD"}, {"v0.1", "HEAD"}, {"v0.1.0", "nowhere"}, {"v0.1.0"}, {"v0.1.0", "HEAD", "x"}} {
		if err := run(t.Context(), args, &bytes.Buffer{}); err == nil {
			t.Errorf("described %q", args)
		}
	}
}
