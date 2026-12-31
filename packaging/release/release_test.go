// SPDX-License-Identifier: AGPL-3.0-only

// Package release_test checks the release scripts (ADR-0015): the release
// notes against a scratch git repository, and the assembly of the release
// files against fake packages. Signing and publishing run only in the
// release workflow.
package release_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// repository makes a git repository in a temporary folder and returns a
// function that runs git in it.
func repository(t *testing.T) (string, func(args ...string) string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	return dir, git
}

// commit makes an empty commit with the given message.
func commit(git func(...string) string, message string) {
	git("commit", "-q", "--allow-empty", "-m", message)
}

func notes(t *testing.T, dir string, args ...string) string {
	t.Helper()
	script, err := filepath.Abs("notes.sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GITHUB_REPOSITORY=example/innkeeper", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.Output()
	if err != nil {
		var stderr []byte
		if exitErr := (*exec.ExitError)(nil); errors.As(err, &exitErr) {
			stderr = exitErr.Stderr
		}
		t.Fatalf("notes.sh %s: %v\n%s", strings.Join(args, " "), err, stderr)
	}
	return string(out)
}

func TestNotes(t *testing.T) {
	dir, git := repository(t)
	commit(git, "feat: first feature")
	git("tag", "v0.1.0")
	commit(git, "fix(agent): restart after a crash")
	commit(git, "feat(web)!: new console layout")
	git("tag", "v0.2.0-rc.1")
	commit(git, "feat(core): join tokens for every role")
	commit(git, "docs: release guide")
	commit(git, "refactor: split the store\n\nBREAKING CHANGE: the store package moved.")
	commit(git, "perf: faster sync")
	commit(git, "ci: cache the toolchain")
	commit(git, "Tidy up")
	git("tag", "v0.2.0-rc.2")
	git("tag", "v0.2.0")
	commit(git, "fix: after the release")

	tests := []struct {
		name    string
		args    []string
		want    []string
		notWant []string
	}{
		{
			name: "the first release has every commit, out of the way",
			args: []string{"v0.1.0"},
			want: []string{
				"**Innkeeper is an alpha**",
				"(https://github.com/example/innkeeper/blob/v0.1.0/docs/alpha.md)",
				"## Changes\n\nThis is the first release.\n\n<details>\n<summary>All commits</summary>\n\n### Features\n\n- First feature (",
			},
		},
		{
			name: "stable release counts from the previous stable tag",
			args: []string{"v0.2.0"},
			want: []string{
				"## Changes since v0.1.0\n",
				"### Breaking changes\n\n- Split the store (",
				"- **web**: New console layout (",
				"### Features\n\n- **core**: Join tokens for every role (",
				"### Fixes\n\n- **agent**: Restart after a crash (",
				"### Performance\n\n- Faster sync (",
				"### Documentation\n\n- Release guide (",
				"### Other changes\n\n- Tidy up (",
				"- Cache the toolchain (",
				"releases/download/v0.2.0/install.sh",
				"sudo bash install.sh --version v0.2.0\n",
				"Built from commit `" + git("rev-parse", "v0.2.0") + "`",
				"`innkeeper-0.2.0.spdx.json`",
				"--certificate-identity https://github.com/example/innkeeper/.github/workflows/release.yml@refs/tags/v0.2.0 \\\n",
			},
			notWant: []string{"First feature", "After the release", "not signed"},
		},
		{
			name: "pre-release counts from the previous tag of any kind",
			args: []string{"v0.2.0-rc.2"},
			want: []string{
				"## Changes since v0.2.0-rc.1\n",
				"### Breaking changes\n\n- Split the store (",
			},
			notWant: []string{"Restart after a crash", "New console layout"},
		},
		{
			name: "dry run from a commit with no tag",
			args: []string{"v0.2.1", "HEAD"},
			want: []string{
				"## Changes since v0.2.0\n\n### Fixes\n\n- After the release (",
				"Built from commit `" + git("rev-parse", "HEAD") + "`",
			},
			notWant: []string{"### Features", "<details>"},
		},
		{
			name:    "an alpha for whoever sells",
			args:    []string{"v0.3.0-alpha.2", "HEAD"},
			want:    []string{"**Innkeeper is an alpha**: for your own sites and apps, on one server"},
			notWant: []string{"beta"},
		},
		{
			name:    "the first beta",
			args:    []string{"v0.3.0", "HEAD"},
			want:    []string{"**Innkeeper is a beta**: for your own sites and apps, and those of your customers, on one server", "/blob/v0.3.0/docs/alpha.md)"},
			notWant: []string{"an alpha"},
		},
		{
			name:    "neither from 1.0 on",
			args:    []string{"v1.0.0", "HEAD"},
			want:    []string{"## Changes since v0.2.0\n"},
			notWant: []string{"alpha", "beta"},
		},
		{
			name:    "unsigned release",
			args:    []string{"--unsigned", "v0.2.0"},
			want:    []string{"This release is not signed", "sha256sum --ignore-missing -c SHA256SUMS"},
			notWant: []string{"cosign verify-blob"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := notes(t, dir, tt.args...)
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("notes lack %q:\n%s", w, got)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(got, w) {
					t.Errorf("notes contain %q:\n%s", w, got)
				}
			}
		})
	}
}

func TestNotesNoChanges(t *testing.T) {
	dir, git := repository(t)
	commit(git, "feat: first feature")
	git("tag", "v0.1.0")
	git("tag", "v0.1.1")
	if got := notes(t, dir, "v0.1.1"); !strings.Contains(got, "## Changes since v0.1.0\n\nNo changes.\n") {
		t.Errorf("notes:\n%s", got)
	}
}

func TestNotesSecurity(t *testing.T) {
	dir, git := repository(t)
	commit(git, "feat: first feature")
	git("tag", "v0.1.0")
	commit(git, "fix(core): look at whose project it is\n\nMore about it.\n\nSecurity: a stranger could read\nthe names of projects\nSecurity:  and of sites\n\nCo-Authored-By: Somebody <a@example.com>")
	commit(git, "docs: how to report\n\nWe say \"Security: x\" in the middle of a line, and Security: here.")
	got := notes(t, dir, "v0.1.1", "HEAD")
	want := "## Changes since v0.1.0\n\n### Security fixes\n\n- A stranger could read the names of projects ("
	if !strings.Contains(got, want) || !strings.Contains(got, ")\n- And of sites (") || strings.Contains(got, "- X\"") || strings.Contains(got, "- Here.") {
		t.Errorf("notes:\n%s", got)
	}
}

// release writes fake release files into a folder and returns it.
func release(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// packages lists the twelve packages of a version, as nFPM names them.
func packages(deb, rpm string) []string {
	var names []string
	for _, pkg := range []string{"innkeeper", "innkeeper-agent", "innkeeper-edge"} {
		names = append(names,
			pkg+"_"+deb+"_amd64.deb", pkg+"_"+deb+"_arm64.deb",
			pkg+"-"+rpm+"-1.x86_64.rpm", pkg+"-"+rpm+"-1.aarch64.rpm")
	}
	return names
}

// describeAs writes a release.json of a version into a folder.
func describeAs(t *testing.T, dir, version string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "release.json"), []byte("{\n  \"version\": \""+version+"\",\n  \"from\": \"0.1.0\"\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assemble(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", append([]string{"assemble.sh"}, args...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestAssemble(t *testing.T) {
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("sha256sum is not installed")
	}
	in := release(t, append(packages("0.2.0~rc.1", "0.2.0~rc.1"), "ik-0.2.0-rc.1-linux-amd64", "ik-0.2.0-rc.1-linux-arm64", "innkeeper-0.2.0-rc.1.spdx.json")...)
	describeAs(t, in, "0.2.0-rc.1")
	out := filepath.Join(t.TempDir(), "release")
	if msg, err := assemble(t, "0.2.0-rc.1", out, in); err != nil {
		t.Fatalf("assemble.sh: %v\n%s", err, msg)
	}

	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	// As they are called on GitHub, which has no "~" in names. v0.1.0-rc.1 could not be installed, as
	// SHA256SUMS had other names than its files.
	want := append(packages("0.2.0.rc.1", "0.2.0.rc.1"),
		"ik-0.2.0-rc.1-linux-amd64", "ik-0.2.0-rc.1-linux-arm64", "innkeeper-0.2.0-rc.1.spdx.json", "innkeeper-whmcs-0.2.0-rc.1.zip", "install.sh", "release.json", "setup.example.yaml", "SHA256SUMS")
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}

	sums, err := os.ReadFile(filepath.Join(out, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(sums)), "\n")
	if len(lines) != len(want)-1 {
		t.Errorf("SHA256SUMS has %d lines, want %d:\n%s", len(lines), len(want)-1, sums)
	}
	for _, line := range lines {
		sum, name, ok := strings.Cut(line, "  ")
		if !ok || len(sum) != 64 || strings.Contains(name, "/") {
			t.Errorf("SHA256SUMS line %q is not \"<sha256>  <name>\"", line)
		}
	}
	check := exec.Command("sha256sum", "--quiet", "-c", "SHA256SUMS")
	check.Dir = out
	if msg, err := check.CombinedOutput(); err != nil {
		t.Errorf("sha256sum -c: %v\n%s", err, msg)
	}
	script, err := os.ReadFile("../install/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	if copied, _ := os.ReadFile(filepath.Join(out, "install.sh")); string(copied) != string(script) {
		t.Error("install.sh is not a copy of packaging/install/install.sh")
	}
}

// TestModuleForWHMCS: the module is where WHMCS looks for it once somebody unpacks the file there,
// says which version it is, and is the same file whoever packs it.
func TestModuleForWHMCS(t *testing.T) {
	pack := func(version string) (string, error) {
		out := t.TempDir()
		msg, err := exec.Command("bash", "whmcs.sh", version, out).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("%w: %s", err, msg)
		}
		return filepath.Join(out, "innkeeper-whmcs-"+version+".zip"), nil
	}
	first, err := pack("0.4.0-rc.1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := pack("0.4.0-rc.1")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(first)
	if b, _ := os.ReadFile(second); len(a) == 0 || !bytes.Equal(a, b) {
		t.Error("two files of the same version differ")
	}
	z, err := zip.OpenReader(first)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = z.Close() }()
	var names []string
	for _, f := range z.File {
		names = append(names, strings.TrimPrefix(f.Name, "modules/servers/innkeeper/"))
	}
	if want := []string{"LICENSE", "clientarea.tpl", "innkeeper.php", "whmcs.json"}; !slices.Equal(names, want) {
		t.Errorf("it has %v, want %v", names, want)
	}
	in, err := z.Open("modules/servers/innkeeper/innkeeper.php")
	if err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(in); err != nil || !strings.Contains(string(b), "INNKEEPER_MODULE_VERSION = '0.4.0-rc.1';") {
		t.Errorf("it does not say its version: %v", err)
	}
	if _, err := pack("0.4'"); err == nil {
		t.Error("it packs any version")
	}
}

func TestAssembleRefuses(t *testing.T) {
	full := append(packages("0.2.0", "0.2.0"), "ik-0.2.0-linux-amd64", "ik-0.2.0-linux-arm64", "innkeeper-0.2.0.spdx.json")
	tests := []struct {
		name  string
		files []string
		// described is the version in release.json; none if empty.
		described, want string
	}{
		{"missing package", full[1:], "0.2.0", "no file like innkeeper_*_amd64.deb"},
		{"two of a package", append(slices.Clone(full), "innkeeper_0.1.0_amd64.deb"), "0.2.0", "several files like innkeeper_*_amd64.deb"},
		{"other version", append(packages("0.1.0", "0.1.0"), "innkeeper-0.2.0.spdx.json"), "0.2.0", "innkeeper_0.1.0_amd64.deb is not version 0.2.0"},
		{"no program for arm64", slices.DeleteFunc(slices.Clone(full), func(n string) bool { return n == "ik-0.2.0-linux-arm64" }), "0.2.0", "no file like ik-0.2.0-linux-arm64"},
		{"no SBOM", full[:len(full)-1], "0.2.0", "no file like innkeeper-0.2.0.spdx.json"},
		{"no description", full, "", "no file like release.json"},
		{"another's description", full, "0.2.0-rc.1", "release.json is not of version 0.2.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := release(t, tt.files...)
			if tt.described != "" {
				describeAs(t, in, tt.described)
			}
			msg, err := assemble(t, "0.2.0", filepath.Join(t.TempDir(), "release"), in)
			if err == nil || !strings.Contains(msg, tt.want) {
				t.Errorf("assemble.sh = %v, %q; want an error with %q", err, msg, tt.want)
			}
		})
	}

	t.Run("output folder not empty", func(t *testing.T) {
		in := release(t, full...)
		out := release(t, "old")
		msg, err := assemble(t, "0.2.0", out, in)
		if err == nil || !strings.Contains(msg, "is not empty") {
			t.Errorf("assemble.sh = %v, %q", err, msg)
		}
	})
}

// TestVersion: what is built after a release has a higher version than it, so
// that its packages can be installed over the release's.
func TestVersion(t *testing.T) {
	dir, git := repository(t)
	script, err := filepath.Abs("../../scripts/version.sh")
	if err != nil {
		t.Fatal(err)
	}
	version := func() string {
		t.Helper()
		cmd := exec.Command("bash", script)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("version.sh: %v\n%s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func() { git("commit", "-q", "--allow-empty", "-m", "chore: something") }

	var got []string
	git("init", "-q")
	commit()
	got = append(got, version())
	for _, tag := range []string{"v0.1.0-rc.1", "v0.1.0", "v0.1.1"} {
		commit()
		git("tag", tag)
		got = append(got, version())
		commit()
		commit()
		got = append(got, version())
	}
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "file")
	got = append(got, version())

	want := []string{
		"0.0.0-dev", "0.1.0-rc.1", "0.1.0-rc.1.dev.2", "0.1.0", "0.1.1-dev.2", "0.1.1", "0.1.2-dev.2", "0.1.2-dev.2.dirty",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("versions = %q, want %q", got, want)
	}
	if _, err := exec.LookPath("dpkg"); err != nil {
		t.Skip("dpkg is not installed")
	}
	// A Debian package has "~" where a version has "-".
	debian := func(v string) string { return strings.Replace(v, "-", "~", 1) }
	for i := 1; i < len(want); i++ {
		if err := exec.Command("dpkg", "--compare-versions", debian(want[i-1]), "lt", debian(want[i])).Run(); err != nil {
			t.Errorf("for apt, %s is not lower than %s", want[i-1], want[i])
		}
	}
}
