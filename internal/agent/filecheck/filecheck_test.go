// SPDX-License-Identifier: AGPL-3.0-only

package filecheck

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/scan"
)

// makers is WordPress.org.
type makers struct {
	answers map[string]string
	asked   []string
}

func (m *makers) RoundTrip(r *http.Request) (*http.Response, error) {
	u := r.URL.String()
	m.asked = append(m.asked, u)
	for part, body := range m.answers {
		if strings.Contains(u, part) {
			status := http.StatusOK
			if after, ok := strings.CutPrefix(body, "404 "); ok {
				status, body = http.StatusNotFound, after
			}
			if body == "down" {
				return nil, errors.New("no way there")
			}
			return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		}
	}
	return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("not found")), Request: r}, nil
}

func aHost(t *testing.T, m *makers) *Host {
	t.Helper()
	return &Host{
		Root: t.TempDir(), Owner: func() (int, int, error) { return os.Getuid(), os.Getgid(), nil }, Chown: func(string, int, int) error { return nil },
		HTTP: &http.Client{Transport: m}, Now: time.Now,
	}
}

func archive(t *testing.T, files map[string]string) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, content := range files {
		w, err := z.Create(name)
		if err == nil {
			_, err = io.WriteString(w, content)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

var (
	tulip  = scan.Item{Kind: scan.Plugin, Slug: "tulip", Version: "1.2", Title: "Tulip", Folder: "sites/a/public/wp-content/plugins/tulip"}
	garden = scan.Item{Kind: scan.Theme, Slug: "garden", Version: "2.0", Title: "Garden", Folder: "sites/a/public/wp-content/themes/garden"}
	core   = scan.Item{Kind: scan.Core, Version: "7.1", Locale: "de_DE", Folder: "sites/a/public"}
)

// The service is played by a function: the agent gives it lists, and takes its answer.
func TestLook(t *testing.T) {
	m := &makers{answers: map[string]string{
		"core/checksums/1.0/?locale=de_DE&version=7.1": `{"checksums":{"index.php":"0"}}`,
		"plugin-checksums/tulip/1.2.json":              `{"files":{"tulip.php":{"sha256":"0"}}}`,
		"theme/garden.2.0.zip":                         archive(t, map[string]string{"garden/style.css": "x"}),
	}}
	h := aHost(t, m)
	var steps []string
	h.Start = func(_ context.Context, acct string) error {
		dir := filepath.Join(h.Root, Dir, acct)
		step, err := os.ReadFile(filepath.Join(dir, scan.TaskFile)) //nolint:gosec // the test's own
		if err != nil {
			return err
		}
		steps = append(steps, string(step))
		answer, name := any(&scan.Report{Files: 3}), scan.ReportFile
		if string(step) == scan.StepFind {
			sold := scan.Item{Kind: scan.Plugin, Slug: "sold", Version: "1", Folder: "x"}
			evil := scan.Item{Kind: scan.Plugin, Slug: "../../etc/x", Version: "1", Folder: "x"}
			answer, name = []scan.WordPress{{Root: "sites/a/public", Core: core, Plugins: []scan.Item{tulip, sold, evil}, Themes: []scan.Item{garden}}}, scan.FoundFile
		}
		b, err := json.Marshal(answer)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "out", name), b, 0o600)
	}
	r, problems, err := h.Look(t.Context(), "rose", NoViruses)
	if err != nil || len(problems) > 0 || r.Files != 3 || !slices.Equal(steps, []string{"find", "look"}) {
		t.Fatalf("%+v, %v, %v, after %q", r, problems, err, steps)
	}
	for _, i := range []scan.Item{core, tulip, garden} {
		if !h.Has(i) {
			t.Errorf("there is no list of %s", i.Label())
		}
	}
	if len(m.asked) != 4 {
		t.Errorf("it asked %q", m.asked)
	}
	// All of it is known now, also that nobody knows one.
	if _, _, err := h.Look(t.Context(), "tulip", NoViruses); err != nil || len(m.asked) != 4 {
		t.Errorf("%v, asked %q", err, m.asked)
	}

	// An answer from before is none.
	h.Start = func(context.Context, string) error { return nil }
	if _, _, err := h.Look(t.Context(), "rose", NoViruses); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("without an answer: %v", err)
	}
	// Nor is a link that the service left.
	h.Start = func(_ context.Context, acct string) error {
		out := filepath.Join(h.Root, Dir, acct, "out")
		_ = os.Remove(filepath.Join(out, scan.FoundFile))
		return os.Symlink("/etc/passwd", filepath.Join(out, scan.FoundFile))
	}
	if _, _, err := h.Look(t.Context(), "rose", NoViruses); err == nil {
		t.Error("a link is an answer")
	}

	// Lists that nobody needs go.
	h.Now = func() time.Time { return time.Now().Add(listsFor + time.Hour) }
	if err := h.Tidy(); err != nil || h.Has(core) {
		t.Errorf("after two months: %v", err)
	}
}

func TestMakersDown(t *testing.T) {
	m := &makers{answers: map[string]string{"plugin-checksums/tulip/1.2.json": "down", "core/checksums": "<html>"}}
	h := aHost(t, m)
	if err := h.prepare("rose"); err != nil {
		t.Fatal(err)
	}
	if problems := h.lists(t.Context(), []scan.Item{core, tulip}); len(problems) != 2 || h.Has(core) || h.Has(tulip) {
		t.Errorf("%v", problems)
	}
	// They are asked again the next time.
	if h.lists(t.Context(), []scan.Item{tulip}); len(m.asked) != 3 {
		t.Errorf("asked %q", m.asked)
	}
}

func TestNewest(t *testing.T) {
	m := &makers{answers: map[string]string{
		"core/version-check/1.7/": `{"offers":[{"current":"7.2"},{"current":"7.1.5"}]}`,
		"plugins/info/1.2/?action=plugin_information&request%5Bfields%5D%5Bratings%5D=0&request%5Bfields%5D%5Bsections%5D=0&request%5Bfields%5D%5Bversions%5D=0&request%5Bslug%5D=tulip": `{"version":"1.3"}`,
		"request%5Bslug%5D=captcha": `404 {"error":"closed","closed":true,"reason":"security-issue"}`,
		"request%5Bslug%5D=sold":    `404 {"error":"Plugin not found."}`,
		"request%5Bslug%5D=odd":     `{"version":"1 <script>"}`,
	}}
	h := aHost(t, m)
	for _, c := range []struct {
		item scan.Item
		want Newest
	}{
		{core, Newest{Version: "7.2"}},
		{tulip, Newest{Version: "1.3"}},
		{scan.Item{Kind: scan.Plugin, Slug: "captcha", Version: "1"}, Newest{Gone: true, Unsafe: true}},
		{scan.Item{Kind: scan.Plugin, Slug: "sold", Version: "1"}, Newest{}},
		{scan.Item{Kind: scan.Plugin, Slug: "odd", Version: "1"}, Newest{}},
	} {
		for range 2 {
			got, err := h.Newest(t.Context(), c.item)
			got.At = time.Time{}
			if err != nil || got != c.want {
				t.Errorf("%s: %+v, %v", c.item.Label(), got, err)
			}
		}
	}
	if len(m.asked) != 5 {
		t.Errorf("asked %d times", len(m.asked))
	}
}

func TestOriginal(t *testing.T) {
	m := &makers{answers: map[string]string{
		"theme/garden.2.0.zip":        archive(t, map[string]string{"garden/style.css": "x", "garden/a/b.php": "<?php"}),
		"core/checksums":              `{"checksums":{"wp-content/themes/rose/style.css":"9dd4e461268c8034f5c8564e155c67a6"}}`, // of an x
		"release/de_DE/wordpress-7.1": archive(t, map[string]string{"wordpress/wp-content/themes/rose/style.css": "x"}),
	}}
	h := aHost(t, m)
	rose := scan.Item{Kind: scan.Theme, Slug: "rose", Version: "3", Title: "Rose", Folder: "sites/a/public/wp-content/themes/rose"}
	all := []scan.WordPress{{Root: "sites/a/public", Core: core, Themes: []scan.Item{garden, rose}}}
	if _, _, err := h.Original(t.Context(), all, garden.Folder+"/style.css"); err == nil {
		t.Error("without a list")
	}
	if err := h.prepare("rose"); err != nil {
		t.Fatal(err)
	}
	h.lists(t.Context(), []scan.Item{core, garden, rose})
	if i, b, err := h.Original(t.Context(), all, garden.Folder+"/a/b.php"); err != nil || string(b) != "<?php" || i != garden {
		t.Errorf("%q of %v, %v", b, i, err)
	}
	// One that came with WordPress, and that nobody else has.
	if i, b, err := h.Original(t.Context(), all, rose.Folder+"/style.css"); err != nil || string(b) != "x" || i != rose {
		t.Errorf("%q of %v, %v", b, i, err)
	}
	for _, p := range []string{garden.Folder + "/../style.css", garden.Folder + "/c.php", "sites/a/public", "other"} {
		if _, _, err := h.Original(t.Context(), all, p); err == nil {
			t.Errorf("%s: a file that is not theirs", p)
		}
	}
	// An archive that somebody changed since.
	m.answers["theme/garden.2.0.zip"] = archive(t, map[string]string{"garden/style.css": "x", "garden/a/b.php": "<?php evil();"})
	if _, _, err := h.Original(t.Context(), all, garden.Folder+"/a/b.php"); err == nil {
		t.Error("another file than in the list")
	}
}

func TestAside(t *testing.T) {
	h := aHost(t, &makers{})
	now := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	h.Now = func() time.Time { return now }
	keep := func(acct, path string) (Aside, error) {
		return h.Keep(acct, Aside{Path: path, SHA256: "s", Size: 5, Mode: 0o644}, func(w io.Writer) error {
			_, err := io.WriteString(w, "hello")
			return err
		})
	}
	a, err := keep("rose", "a.php")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	b, err := keep("rose", "b.php")
	if err != nil {
		t.Fatal(err)
	}
	if all, err := h.Asides("rose"); err != nil || len(all) != 2 || all[0] != b || all[1] != a {
		t.Errorf("%+v, %v", all, err)
	}
	if fi, err := os.Stat(h.aside("rose", a.ID)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", fi, err)
	}
	got, f, err := h.Kept("rose", a.ID)
	if err != nil || got != a {
		t.Fatalf("%+v, %v", got, err)
	}
	content, _ := io.ReadAll(f)
	_ = f.Close()
	if string(content) != "hello" {
		t.Errorf("%q", content)
	}
	for _, bad := range [][2]string{{"tulip", a.ID}, {"rose", "../rose/" + a.ID}, {"../rose", a.ID}, {"rose", ""}} {
		if _, _, err := h.Kept(bad[0], bad[1]); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	// One that cannot be read is not kept in part.
	if _, err := h.Keep("rose", Aside{}, func(io.Writer) error { return errors.New("no") }); err == nil {
		t.Error("it is kept")
	}
	if files, _ := os.ReadDir(h.aside("rose")); len(files) != 4 {
		t.Errorf("%d files", len(files))
	}
	now = now.Add(AsideFor - time.Hour)
	if err := h.TidyAside("rose"); err != nil {
		t.Fatal(err)
	}
	if all, _ := h.Asides("rose"); len(all) != 1 || all[0] != b {
		t.Errorf("after 90 days: %+v", all)
	}
	if err := h.Forget("rose"); err != nil {
		t.Fatal(err)
	}
	if all, err := h.Asides("rose"); err != nil || len(all) != 0 {
		t.Errorf("%+v, %v", all, err)
	}
	if h.Forget("../x") == nil || h.Forget("") == nil {
		t.Error("it forgets what is no account")
	}
}
