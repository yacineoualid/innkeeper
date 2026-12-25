// SPDX-License-Identifier: AGPL-3.0-only

// Command describe writes a release's release.json, by which an installation of
// Innkeeper knows what the release changes, and whether it mends a security
// problem (ADR-0033, decision 3). Run it in the repository's folder:
//
//	go run ./packaging/release/describe TAG [REF] > release.json
//
// It is made of the commits up to REF (TAG by default). A commit that mends a
// security problem says so in a line of its message, for those who run a
// server:
//
//	Security: a stranger could read the names of projects
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yacineoualid/innkeeper/internal/updates/release"
	"github.com/yacineoualid/innkeeper/internal/version"
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "describe:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) < 1 || len(args) > 2 {
		return errors.New("usage: describe TAG [REF]")
	}
	tag, ref := args[0], args[len(args)-1]
	r := release.Release{Version: strings.TrimPrefix(tag, "v")}
	if !strings.HasPrefix(tag, "v") || !version.Valid(r.Version) {
		return fmt.Errorf("%s is not a release's tag", tag)
	}
	oldest, err := os.ReadFile("packaging/release/oldest")
	if err != nil {
		return err
	}
	if r.From = strings.TrimSpace(string(oldest)); !version.Valid(r.From) {
		return fmt.Errorf("packaging/release/oldest has %q", r.From)
	}
	date, err := command(ctx, "git", "log", "-1", "--format=%cd", "--date=format-local:%Y-%m-%d", ref, "--")
	if err != nil {
		return err
	}
	r.Date = strings.TrimSpace(date)
	previous, err := command(ctx, "packaging/release/previous.sh", tag, ref)
	if err != nil {
		return err
	}
	// The first release changes nothing for anybody.
	if previous = strings.TrimSpace(previous); previous != "" {
		if r.Changes, err = changes(ctx, previous+".."+ref); err != nil {
			return err
		}
	}
	if r.Security, err = security(ctx, r.Version, ref); err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(r)
}

var subjectRE = regexp.MustCompile(`^([a-z]+)(?:\([^)]*\))?(!)?: (.+)$`)

// changes lists what a range of commits changes for people: features, fixes,
// and what works in another way.
func changes(ctx context.Context, commits string) ([]release.Change, error) {
	log, err := command(ctx, "git", "log", "--no-merges", "--format=%s%x1f%b%x1e", commits, "--")
	if err != nil {
		return nil, err
	}
	var out []release.Change
	for entry := range strings.SplitSeq(log, "\x1e") {
		subject, body, _ := strings.Cut(strings.TrimLeft(entry, "\n"), "\x1f")
		m := subjectRE.FindStringSubmatch(subject)
		if m == nil {
			continue
		}
		kind := map[string]string{"feat": release.Feature, "fix": release.Fix}[m[1]]
		if m[2] != "" || breakingRE.MatchString(body) {
			kind = release.Breaking
		}
		if kind != "" {
			out = append(out, release.Change{Kind: kind, Text: sentence(m[3])})
		}
	}
	order := []string{release.Breaking, release.Feature, release.Fix}
	slices.SortStableFunc(out, func(a, b release.Change) int { return slices.Index(order, a.Kind) - slices.Index(order, b.Kind) })
	return out[:min(len(out), release.MaxChanges)], nil
}

var (
	breakingRE = regexp.MustCompile(`(?m)^BREAKING[ -]CHANGE: `)
	securityRE = regexp.MustCompile(`^Security: *(\S.*)$`)
	trailerRE  = regexp.MustCompile(`^[A-Za-z][A-Za-z-]*: `)
)

// securityLines returns the sentences of a commit's message that begin with
// "Security: ". One goes on until an empty line, or another line of that kind.
func securityLines(message string) []string {
	var out []string
	going := false
	for line := range strings.Lines(message) {
		line = strings.TrimSpace(line)
		switch m := securityRE.FindStringSubmatch(line); {
		case m != nil:
			out, going = append(out, m[1]), true
		case line == "" || trailerRE.MatchString(line):
			going = false
		case going:
			out[len(out)-1] += " " + line
		}
	}
	return out
}

// security lists every security problem that was mended up to ref, the newest
// first, each with the first release that has the commit. An installation
// skips releases, so the newest one names them all.
func security(ctx context.Context, newest, ref string) ([]release.Mended, error) {
	log, err := command(ctx, "git", "log", "--extended-regexp", "--grep=^Security: *[^ ]", "--format=%H%x1f%B%x1e", ref, "--")
	if err != nil {
		return nil, err
	}
	var out []release.Mended
	for entry := range strings.SplitSeq(log, "\x1e") {
		commit, message, ok := strings.Cut(strings.TrimLeft(entry, "\n"), "\x1f")
		if !ok {
			continue
		}
		tags, err := command(ctx, "git", "tag", "--contains", commit, "--merged", ref, "--list", "v[0-9]*")
		if err != nil {
			return nil, err
		}
		first := newest
		for tags := bufio.NewScanner(strings.NewReader(tags)); tags.Scan(); {
			v := strings.TrimPrefix(tags.Text(), "v")
			if c, err := version.Compare(v, first); err == nil && c < 0 {
				first = v
			}
		}
		for _, text := range securityLines(message) {
			out = append(out, release.Mended{Version: first, Text: sentence(text)})
		}
	}
	return out[:min(len(out), release.MaxChanges)], nil
}

// sentence begins with a capital letter.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

func command(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // git, and a script of this folder
	cmd.Env = append(os.Environ(), "TZ=UTC", "LC_ALL=C.UTF-8")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}
