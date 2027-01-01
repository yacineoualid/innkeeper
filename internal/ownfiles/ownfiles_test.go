// SPDX-License-Identifier: AGPL-3.0-only

package ownfiles

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// folder makes one with these files, each with what it has in it.
func folder(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestFind(t *testing.T) {
	dir := folder(t, map[string]string{
		"sites/shop/public/functions.php": "1", "sites/shop/public/wp-content/themes/tulips/functions.php": "12", "sites/shop/public/old-functions.php": "",
		"sites/shop/public/Functions.php.bak": "", "sites/shop/public/style.css": "", "Rechnung März 2026.pdf": "", "functions/readme.txt": "",
	})
	if err := os.Symlink("/etc", filepath.Join(dir, "functions-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(dir, "round")); err != nil {
		t.Fatal(err)
	}
	paths := func(name string) []string {
		t.Helper()
		got, err := Find(t.Context(), dir, name)
		if err != nil || got.More {
			t.Fatalf("%q: %v, %v", name, err, got.More)
		}
		out := []string{}
		for _, f := range got.Files {
			out = append(out, f.Type[:1]+" "+f.Path)
		}
		return out
	}
	want := []string{
		"f sites/shop/public/functions.php", "f sites/shop/public/wp-content/themes/tulips/functions.php", // the name itself
		"f sites/shop/public/Functions.php.bak", // begins with it
		"f sites/shop/public/old-functions.php", // has it
	}
	if got := paths("FUNCTIONS.php"); !slices.Equal(got, want) {
		t.Errorf("found %q, want %q", got, want)
	}
	if got := paths("func"); len(got) != 6 || got[0] != "d functions" || got[1] != "l functions-link" {
		t.Errorf("folders and links: %q", got)
	}
	if got := paths("märz rech"); !slices.Equal(got, []string{"f Rechnung März 2026.pdf"}) {
		t.Errorf("two words: %q", got)
	}
	if got := paths("nothing"); len(got) != 0 {
		t.Errorf("nothing: %q", got)
	}
	got, err := Find(t.Context(), dir, "tulips")
	if err != nil || len(got.Files) != 1 || got.Files[0].Mode != 0o750 {
		t.Errorf("a folder: %v, %v", got, err)
	}
	if _, err := Find(t.Context(), filepath.Join(dir, "none"), "x"); err == nil {
		t.Error("it looks where nothing is")
	}
	if _, err := Find(t.Context(), dir, "  "); err == nil {
		t.Error("it looks for nothing")
	}
	over, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if got, err := Find(over, dir, "func"); err != nil || !got.More {
		t.Errorf("without time: %v, %v", got, err)
	}
}

// TestFindMany: only the best ones are named, and it says so.
func TestFindMany(t *testing.T) {
	files := map[string]string{}
	for i := range MaxFound + 5 {
		files[fmt.Sprintf("uploads/%03d/photo.jpg", i)] = ""
	}
	files["photo"] = ""
	got, err := Find(t.Context(), folder(t, files), "photo")
	if err != nil || len(got.Files) != MaxFound || !got.More || got.Files[0].Path != "photo" || got.Files[1].Path != "uploads/000/photo.jpg" {
		t.Errorf("%d found, more: %v, %v", len(got.Files), got.More, err)
	}
}

// parts reads what Pack writes.
func parts(t *testing.T, out []byte) (Packing, *zip.Reader) {
	t.Helper()
	line, rest, _ := bytes.Cut(out, []byte("\n"))
	var p Packing
	if err := json.Unmarshal(line, &p); err != nil {
		t.Fatalf("the first line is %q: %v", line, err)
	}
	if p.Problem != "" {
		return p, nil
	}
	z, err := zip.NewReader(bytes.NewReader(rest), int64(len(rest)))
	if err != nil {
		t.Fatal(err)
	}
	return p, z
}

func TestPack(t *testing.T) {
	long := strings.Repeat("h1 { color: teal }\n", 5000)
	dir := folder(t, map[string]string{"tulips/style.css": long, "tulips/img/größe.jpg": "JPEG", "tulips/empty/x": "", "secret": "s3cret"})
	in := filepath.Join(dir, "tulips")
	if err := os.Remove(filepath.Join(in, "empty/x")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../secret", filepath.Join(in, "link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(in, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Main(t.Context(), []string{"pack", "-dir", in}, nil, &out); err != nil {
		t.Fatal(err)
	}
	size := out.Len()
	p, z := parts(t, out.Bytes())
	if p.Files != 2 || p.Bytes != int64(len(long)+4) || size > len(long)/2 {
		t.Errorf("it says %+v, and has %d bytes", p, size)
	}
	has := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		has[f.Name] = string(b)
	}
	if len(has) != 4 || has["tulips/style.css"] != long || has["tulips/img/größe.jpg"] != "JPEG" {
		t.Errorf("it has %d parts", len(has))
	}
	for _, name := range []string{"tulips/img/", "tulips/empty/"} {
		if _, ok := has[name]; !ok {
			t.Errorf("the folder %s is not there", name)
		}
	}

	if err := os.Symlink(in, filepath.Join(dir, "way")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"secret", "way"} { // a file, and a link to a folder
		out.Reset()
		if err := Pack(t.Context(), filepath.Join(dir, name), &out); err != nil {
			t.Fatal(err)
		}
		if p, _ := parts(t, out.Bytes()); p.Problem != "This is no folder." {
			t.Errorf("%s: %+v", name, p)
		}
	}
	if err := Pack(t.Context(), filepath.Join(dir, "none"), io.Discard); err == nil {
		t.Error("it packs what is not there")
	}
}

// TestPackTooMuch: a file with a hole in it is large and takes no room.
func TestPackTooMuch(t *testing.T) {
	dir := folder(t, map[string]string{"a": ""})
	if err := os.Truncate(filepath.Join(dir, "a"), MaxPacked+1); err != nil {
		t.Skip("no such large files here:", err)
	}
	var out bytes.Buffer
	if err := Pack(t.Context(), dir, &out); err != nil {
		t.Fatal(err)
	}
	if p, _ := parts(t, out.Bytes()); !strings.HasPrefix(p.Problem, "There is too much in it") {
		t.Errorf("it says %+v", p)
	}
}

func TestUses(t *testing.T) {
	dir := folder(t, map[string]string{
		"shop/public/wp-config.php":                  "<?php define( 'DB_NAME', 'annas_shop' );\ndefine( 'DB_USER', 'annas_shop' );",
		"shop/public/wp-content/plugins/config.php":  "annas_old",
		"journal/.env":                               "APP_ENV=production\nDB_DATABASE=annas_journal\n",
		"journal/.env.example":                       "DB_DATABASE=annas_shop\n",
		"journal/vendor/laravel/config/database.php": "annas_old",
		"reports/public/api/config/connection.php":   "new PDO('pgsql:host=127.0.0.1;dbname=annas_reports'); $b = \"annas_shop\";",
		"notes/public/index.php":                     "annas_shop is in no settings here",
		"near/public/config.php":                     "annas_shop2 xannas_shop annas_shop_old",
	})
	site := func(name string) Site { return Site{Name: name, Root: filepath.Join(dir, name)} }
	q := Question{Sites: []Site{site("shop"), site("journal"), site("reports"), site("notes"), site("near"), site("gone")}, Databases: []string{"annas_shop", "annas_journal", "annas_reports", "annas_old"}}
	in, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Main(t.Context(), []string{"uses"}, bytes.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	var got []Use
	if err := json.NewDecoder(bufio.NewReader(&out)).Decode(&got); err != nil {
		t.Fatal(err)
	}
	want := []Use{
		{"shop", "annas_shop", "public/wp-config.php"},
		{"journal", "annas_journal", ".env"},
		{"reports", "annas_reports", "public/api/config/connection.php"},
		{"reports", "annas_shop", "public/api/config/connection.php"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("it says %v, want %v", got, want)
	}
}

func TestMainKnowsWhatItIsAsked(t *testing.T) {
	for _, args := range [][]string{nil, {"find"}, {"find", "-dir", "/x"}, {"pack"}, {"delete", "-dir", "/x"}, {"pack", "-dir", "/x", "more"}} {
		if err := Main(t.Context(), args, strings.NewReader(""), io.Discard); err == nil {
			t.Errorf("%q is no error", args)
		}
	}
	if err := Main(t.Context(), []string{"uses"}, strings.NewReader("no JSON"), io.Discard); err == nil {
		t.Error("it answers no question")
	}
}
