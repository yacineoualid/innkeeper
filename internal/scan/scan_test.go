// SPDX-License-Identifier: AGPL-3.0-only

package scan

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // as WordPress.org does
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const site = "sites/blog/public/"

// aHome is a home with a WordPress in it, as its makers published it.
func aHome(t *testing.T) (dir string, lists map[string]*Original) {
	t.Helper()
	dir = t.TempDir()
	put(t, dir, map[string]string{
		site + "index.php":                              "<?php require 'wp-blog-header.php';",
		site + "readme.html":                            "<p>WordPress</p>",
		site + "wp-config.php":                          "<?php $table_prefix = 'wp_';",
		site + "wp-admin/index.php":                     "<?php echo 'admin';",
		site + "wp-includes/version.php":                "<?php\n$wp_version = '7.1';\n$wp_local_package = 'de_DE';\n",
		site + "wp-includes/js/jquery.js":               "window.$ = 1;",
		site + "wp-content/index.php":                   "<?php // Silence is golden.",
		site + "wp-content/plugins/index.php":           "<?php // Silence is golden.",
		site + "wp-content/plugins/tulip/tulip.php":     "<?php\n/**\n * Plugin Name: Tulip & Rose\n * Version: 1.2\n */",
		site + "wp-content/plugins/tulip/lib.php":       "<?php function tulip() {}",
		site + "wp-content/plugins/sold/sold.php":       "<?php /* Plugin Name: Sold\r\nVersion: 3 */",
		site + "wp-content/themes/garden/style.css":     "/*\nTheme Name: Garden\nVersion: 2.0\n*/",
		site + "wp-content/themes/garden/functions.php": "<?php add_action('init', 'garden');",
		site + "wp-content/uploads/2026/index.php":      "<?php // Silence is golden.",
		site + "wp-content/uploads/2026/rose.jpg":       "\xff\xd8\xff",
		"sites/old/public/a.php":                        "<?php echo 1;",
		"notes.txt":                                     "hello",
	})
	sum := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, site, name))
		if err != nil {
			t.Fatal(err)
		}
		s := md5.Sum(b) //nolint:gosec // as above
		return hex.EncodeToString(s[:])
	}
	core, err := CoreList(strings.NewReader(fmt.Sprintf(`{"checksums":{"index.php":%q,"readme.html":%q,"wp-admin/index.php":%q,"wp-includes/version.php":%q,"wp-includes/js/jquery.js":%q,"wp-content/plugins/akismet/akismet.php":"x"}}`,
		sum("index.php"), sum("readme.html"), sum("wp-admin/index.php"), sum("wp-includes/version.php"), sum("wp-includes/js/jquery.js"))))
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := PluginList(strings.NewReader(fmt.Sprintf(`{"plugin":"tulip","files":{"tulip.php":{"md5":%q},"lib.php":{"md5":["0",%q]}}}`,
		sum("wp-content/plugins/tulip/tulip.php"), strings.ToUpper(sum("wp-content/plugins/tulip/lib.php")))))
	if err != nil {
		t.Fatal(err)
	}
	archive := anArchive(t, map[string]string{"garden/": "", "garden/style.css": "/*\nTheme Name: Garden\nVersion: 2.0\n*/", "garden/functions.php": "<?php add_action('init', 'garden');"})
	theme, err := ArchiveList(archive, archive.Size())
	if err != nil {
		t.Fatal(err)
	}
	return dir, map[string]*Original{"core@7.1@de_DE": core, "plugin@tulip@1.2": plugin, "theme@garden@2.0": theme}
}

func anArchive(t *testing.T, files map[string]string) *bytes.Reader {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, content := range files {
		w, err := z.Create(name)
		if err == nil {
			_, err = w.Write([]byte(content))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(b.Bytes())
}

func put(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		name = filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil { //nolint:gosec // as in a home
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil { //nolint:gosec // as in a home
			t.Fatal(err)
		}
	}
}

func lookAt(t *testing.T, dir string, o Options) *Report {
	t.Helper()
	home, err := OpenHome(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = home.Close() }()
	o.Now = time.Now
	r, err := Look(context.Background(), home, o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func short(r *Report) []string {
	out := []string{}
	for _, f := range r.Findings {
		s := string(f.Kind) + " " + strings.TrimPrefix(f.Path, site)
		for _, sign := range f.Signs {
			s += " " + string(sign)
		}
		if f.Of != "" {
			s += " (" + f.Of + ")"
		}
		if f.Original {
			s += " original"
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func TestLook(t *testing.T) {
	dir, lists := aHome(t)
	seen := &Seen{}
	r := lookAt(t, dir, Options{Originals: lists, Seen: seen})
	if len(r.Findings) > 0 || r.Files != 17 {
		t.Fatalf("a home as it should be: %d files, %q", r.Files, short(r))
	}
	if len(r.WordPress) != 1 || r.WordPress[0].Core.Label() != "WordPress 7.1" || len(r.WordPress[0].Plugins) != 2 || r.WordPress[0].Plugins[1].Label() != "Tulip & Rose 1.2" ||
		r.WordPress[0].Plugins[0].Label() != "Sold 3" || len(r.WordPress[0].Themes) != 1 {
		t.Errorf("WordPress: %+v", r.WordPress)
	}

	put(t, dir, map[string]string{
		site + "index.php":                          "<?php @include '/tmp/x'; require 'wp-blog-header.php';",
		site + "readme.html":                        "<p>Ours</p>",
		site + "new.php":                            "<?php echo 'ours';",
		site + "shop/index.php":                     "<?php echo 'a shop beside it';",
		site + "wp-admin/admin-cache.php":           "<?php echo 'not theirs';",
		site + "wp-includes/js/jquery.js":           "window.$ = 1; steal();",
		site + "wp-includes/js/new.js":              "nobody minds",
		site + "wp-content/plugins/tulip/lib.php":   "<?php eval($_POST['x']);",
		site + "wp-content/plugins/tulip/cache.php": "<?php echo 'not theirs';",
		site + "wp-content/plugins/sold/more.php":   "<?php echo 'who knows';",
		site + "wp-content/plugins/sold/bad.php":    "<?php eval($_POST['x']);",
		site + "wp-content/uploads/2026/x.php":      "<?php echo 'hello';",
		site + "wp-content/uploads/2026/x.jpg":      "\xff\xd8<?php eval($_POST['x']);",
		"sites/old/public/b.php":                    "<?php eval($_POST['x']);",
		"sites/old/node_modules/b.php":              "<?php eval($_POST['x']);",
	})
	want := []string{
		"added wp-admin/admin-cache.php (WordPress 7.1)",
		"added wp-content/plugins/tulip/cache.php (Tulip & Rose 1.2)",
		"changed index.php (WordPress 7.1) original",
		"changed wp-content/plugins/tulip/lib.php runs_request (Tulip & Rose 1.2) original",
		"changed wp-includes/js/jquery.js (WordPress 7.1) original",
		"harmful sites/old/public/b.php runs_request",
		"harmful wp-content/plugins/sold/bad.php runs_request (Sold 3)",
		"harmful wp-content/uploads/2026/x.jpg code_in_picture",
		"out_of_place wp-content/uploads/2026/x.php",
	}
	for range 2 { // What was found is found again.
		r = lookAt(t, dir, Options{Originals: lists, Seen: seen})
		if got := short(r); !slices.Equal(got, want) {
			t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	if r.Read != len(want) {
		t.Errorf("the second time, it read %d files", r.Read)
	}

	// Without the makers' lists, only the signs speak.
	if r = lookAt(t, dir, Options{}); len(r.Findings) != 5 {
		t.Errorf("without lists: %q", short(r))
	}
}

// A theme that came with WordPress may be in no list but that of WordPress.
func TestLookBundled(t *testing.T) {
	dir, lists := aHome(t)
	sum := func(name string) []string {
		b, err := os.ReadFile(filepath.Join(dir, site, name))
		if err != nil {
			t.Fatal(err)
		}
		s := md5.Sum(b) //nolint:gosec // as above
		return []string{hex.EncodeToString(s[:])}
	}
	core := lists["core@7.1@de_DE"]
	for _, name := range []string{"style.css", "functions.php"} {
		core.Files["wp-content/themes/garden/"+name] = sum("wp-content/themes/garden/" + name)
	}
	delete(lists, "theme@garden@2.0")
	put(t, dir, map[string]string{site + "wp-content/themes/garden/functions.php": "<?php other();"})
	r := lookAt(t, dir, Options{Originals: lists})
	if got := short(r); len(got) != 1 || got[0] != "changed wp-content/themes/garden/functions.php (Garden 2.0) original" || !r.WordPress[0].Themes[0].Compared {
		t.Errorf("with the version that came with it: %q", got)
	}
	// Somebody updated it since.
	put(t, dir, map[string]string{site + "wp-content/themes/garden/style.css": "/*\nTheme Name: Garden\nVersion: 2.1\n*/"})
	if r := lookAt(t, dir, Options{Originals: lists}); len(r.Findings) != 0 || r.WordPress[0].Themes[0].Compared {
		t.Errorf("with a newer one: %q", short(r))
	}
}

// A file whose time somebody set back is read again all the same.
func TestLookTimeSetBack(t *testing.T) {
	dir, lists := aHome(t)
	seen, name := &Seen{}, filepath.Join(dir, "sites/old/public/a.php")
	lookAt(t, dir, Options{Originals: lists, Seen: seen})
	fi, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(name, []byte("<?=`$_GET[c]`"), 0o644); err != nil || os.Chtimes(name, fi.ModTime(), fi.ModTime()) != nil { //nolint:gosec // as in a home
		t.Fatal(err)
	}
	if after, _ := os.Stat(name); after.Size() != fi.Size() || !after.ModTime().Equal(fi.ModTime()) {
		t.Fatal("the trick needs the same size and time")
	}
	if r := lookAt(t, dir, Options{Originals: lists, Seen: seen}); len(r.Findings) != 1 {
		t.Errorf("got %q", short(r))
	}
}

func TestSeenKept(t *testing.T) {
	dir, lists := aHome(t)
	seen := &Seen{}
	first := lookAt(t, dir, Options{Originals: lists, Seen: seen})
	var b bytes.Buffer
	if err := seen.Write(&b); err != nil {
		t.Fatal(err)
	}
	if b.Len() != first.Read*8 {
		t.Errorf("%d bytes for %d files", b.Len(), first.Read)
	}
	again, err := ReadSeen(&b)
	if err != nil {
		t.Fatal(err)
	}
	if r := lookAt(t, dir, Options{Originals: lists, Seen: again}); r.Read != 0 {
		t.Errorf("it read %d files again", r.Read)
	}
	// With another list, it compares again.
	lists["core@7.1@de_DE"], _ = original(map[string][]string{"index.php": {"other"}})
	if r := lookAt(t, dir, Options{Originals: lists, Seen: again}); !slices.Contains(short(r), "changed index.php (WordPress 7.1) original") {
		t.Errorf("with another list: %q", short(r))
	}
	if _, err := ReadSeen(strings.NewReader("abc")); err == nil {
		t.Error("half a number is read")
	}
}

// What a project can put in the way.
func TestLookTricks(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	put(t, outside, map[string]string{"secret.php": "<?php eval($_POST['x']);"})
	put(t, dir, map[string]string{
		"a\nb.php":                          "<?php eval($_POST['x']);",
		"\xff.php":                          "<?php eval($_POST['x']);",
		strings.Repeat("d/", 100) + "x.php": "<?php eval($_POST['x']);",
	})
	for name, to := range map[string]string{"link.php": filepath.Join(outside, "secret.php"), "folder": outside, "around": "."} {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Mkfifo(filepath.Join(dir, "pipe.php"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := lookAt(t, dir, Options{})
	if got := short(r); !slices.Equal(got, []string{"harmful ?.php runs_request", "harmful a?b.php runs_request"}) {
		t.Errorf("got %q", got)
	}

	// Very many: those with a sign come first.
	many := map[string]string{site + "wp-includes/version.php": "<?php\n$wp_version = '7.1';"}
	for i := range 150 {
		many[fmt.Sprintf("%swp-content/uploads/a%d.php", site, i)] = "<?php echo 1;"
		many[fmt.Sprintf("%swp-content/uploads/b%d.php", site, i)] = "<?php eval($_POST['x']);"
	}
	dir = t.TempDir()
	put(t, dir, many)
	r = lookAt(t, dir, Options{})
	signs := 0
	for _, f := range r.Findings {
		if len(f.Signs) > 0 {
			signs++
		}
	}
	if len(r.Findings) != MaxFindings || r.More != 100 || signs != 150 {
		t.Errorf("%d findings, %d with a sign, and %d more", len(r.Findings), signs, r.More)
	}

	// No time.
	ctx, cancel := context.WithDeadline(context.Background(), time.Now())
	defer cancel()
	home, err := OpenHome(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = home.Close() }()
	if r, err := Look(ctx, home, Options{Now: time.Now}); err != nil || !r.Partial {
		t.Errorf("without time: %+v, %v", r, err)
	}
}

func TestItems(t *testing.T) {
	for i, want := range map[Item]string{
		{Kind: Core, Version: "7.1", Locale: "en_US"}:            "core@7.1@en_US",
		{Kind: Core, Version: "7.1", Locale: "de_CH_informal"}:   "core@7.1@de_CH_informal",
		{Kind: Core, Version: "7.1", Locale: "../x"}:             "",
		{Kind: Plugin, Slug: "contact-form-7", Version: "6.0.1"}: "plugin@contact-form-7@6.0.1",
		{Kind: Plugin, Slug: "a/b", Version: "1"}:                "",
		{Kind: Plugin, Slug: "a..b", Version: "1"}:               "",
		{Kind: Plugin, Slug: "a", Version: ""}:                   "",
		{Kind: Plugin, Slug: "a", Version: "1/../2"}:             "",
		{Kind: Theme, Slug: "garden", Version: "1 beta"}:         "",
		{Kind: "x", Slug: "garden", Version: "1"}:                "",
	} {
		if got := i.Key(); got != want {
			t.Errorf("%+v: %q, want %q", i, got, want)
		}
	}
}

func TestLists(t *testing.T) {
	if _, err := CoreList(strings.NewReader(`{"checksums":false}`)); err == nil {
		t.Error("a list of a version that nobody knows")
	}
	for _, in := range []string{"", "[]", `{"files":{}}`, `{"files":{"a":{"sha256":3}}}`} {
		if _, err := PluginList(strings.NewReader(in)); err == nil {
			t.Errorf("%q is a list", in)
		}
	}
	z := anArchive(t, map[string]string{"a/x.php": "<?php echo 1;", "a/b/y.php": "y"})
	var b bytes.Buffer
	if err := FromArchive(&b, z, z.Size(), "x.php", 100); err != nil || b.String() != "<?php echo 1;" {
		t.Errorf("%q, %v", b.String(), err)
	}
	if err := FromArchive(&b, z, z.Size(), "x.php", 5); err == nil {
		t.Error("more than asked for")
	}
	if err := FromArchive(&b, z, z.Size(), "z.php", 100); err == nil {
		t.Error("a file that is not there")
	}
	o, err := ArchiveList(z, z.Size())
	if err != nil || len(o.Files["b/y.php"]) != 1 {
		t.Errorf("%+v, %v", o, err)
	}
}

// ClamAV is played by a log: the service lists what it should look at, and adds what it said.
func TestStepsWithClamAV(t *testing.T) {
	dir, lists := aHome(t)
	base := t.TempDir()
	out, originals, task := filepath.Join(base, "out"), filepath.Join(base, "originals"), filepath.Join(base, "step")
	for _, d := range []string{out, originals} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for k, o := range lists {
		b, err := json.Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(originals, k+".json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(what string) (list []string, r Report) {
		t.Helper()
		if err := os.WriteFile(task, []byte(what), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := step(t.Context(), dir, originals, task, out); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if err := ReadAnswer(out, ReportFile, &r); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(out, ListFile)) //nolint:gosec // the test's own
		return strings.Fields(string(b)), r
	}
	says := func(log string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(out, LogFile), []byte(log+"Scanned files: 3\nTotal errors: 0\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if list, r := run(StepLookNew); len(list) != 17 || len(r.Findings) != 0 {
		t.Fatalf("at first, it lists %d of 17 files, and finds %q", len(list), short(&r))
	}
	says("")
	run(StepViruses)
	put(t, dir, map[string]string{"sites/old/public/setup.exe": "MZ", "sites/old/public/a: b.exe": "MZ2", site + "wp-admin/x.php": "<?php eval($_POST['x']);", "sites/old/a\nb": "x"})
	list, _ := run(StepLookNew)
	if len(list) != 4 || !slices.Contains(list, "/files/sites/old/public/setup.exe") { // one has a space in it
		t.Errorf("then it lists %q", list)
	}
	says("\n----\n/files/sites/old/public/setup.exe: Win.Trojan.X-1 FOUND\n/files/sites/old/public/a: b.exe: Win.Trojan.Y FOUND\n/files/" + site + "wp-admin/x.php: Php.Shell FOUND\n/files/gone.exe: Z FOUND\n/files/../../etc/passwd: Z FOUND\n/etc/passwd: Z FOUND\nodd FOUND\n")
	want := []string{"harmful wp-admin/x.php runs_request (WordPress 7.1)", "virus sites/old/public/a: b.exe", "virus sites/old/public/setup.exe"}
	if _, r := run(StepViruses); !slices.Equal(short(&r), want) || r.Findings[1].Name == "" && r.Findings[0].Name == "" {
		t.Errorf("ClamAV said: %q, want %q", short(&r), want)
	}
	// What did not change is not looked at again, and still found.
	list, r := run(StepLookNew)
	if len(list) != 1 || !slices.Equal(short(&r), want) { // the one with a sign is looked at each time
		t.Errorf("the next night: %q, %q", list, short(&r))
	}
	says("")
	run(StepViruses)
	put(t, dir, map[string]string{"sites/old/public/setup.exe": "harmless"})
	if list, r := run(StepLookNew); len(list) != 2 || !slices.Equal(short(&r), want[:2]) {
		t.Errorf("once it changed: %q, %q", list, short(&r))
	}
	if list, _ := run(StepLookAll); len(list) != 21 { // with the space
		t.Errorf("all of them: %d", len(list))
	}
	// ClamAV could read nothing, and ends as if all were well.
	for _, log := range []string{"", "Scanned files: 0\nTotal errors: 21\n"} {
		if err := os.WriteFile(filepath.Join(out, LogFile), []byte(log), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, r := run(StepViruses); !r.Unread {
			t.Errorf("after %q, nothing is wrong", log)
		}
	}
	if err := os.WriteFile(filepath.Join(out, ListFile), []byte("/files/gone\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, r := run(StepViruses); r.Unread {
		t.Error("the files that it should have read are gone, and that is a problem")
	}
	if _, err := os.Stat(filepath.Join(out, SeenFile)); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", "other"} {
		if err := os.WriteFile(task, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if step(t.Context(), dir, originals, task, out) == nil {
			t.Errorf("%q is a step", bad)
		}
	}
}
