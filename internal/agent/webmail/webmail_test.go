// SPDX-License-Identifier: AGPL-3.0-only

package webmail

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/pinned"
)

const (
	anna = "637e7edf-60cf-4441-940c-0b9de7f824f6"
	bert = "3c20756f-fe5e-465e-83f7-e7a49e061303"
)

// installer has a Roundcube with only a few files.
func installer(t *testing.T) (*Installer, *int) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, n := range []string{
		"index.php", "public_html/index.php", "public_html/installer.php", "installer/index.php", "bin/deluser.sh", "program/include/iniset.php", "SQL/sqlite.initial.sql", "SQL/mysql.initial.sql",
		"plugins/archive/archive.php", "plugins/enigma/enigma.php", "plugins/filesystem_attachments/filesystem_attachments.php", "config/defaults.inc.php", "config/config.inc.php.sample", "temp/.htaccess",
	} {
		if err := tw.WriteHeader(&tar.Header{Name: "roundcubemail-1/" + n, Mode: 0o644, Size: int64(len(n)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(n))
	}
	_, _ = tw.Close(), gz.Close()
	sum, fetched := sha256.Sum256(buf.Bytes()), 0
	return &Installer{
		Files: pinned.Files{Root: t.TempDir(), Fetch: func(context.Context, string) (io.ReadCloser, error) {
			fetched++
			return io.NopCloser(bytes.NewReader(buf.Bytes())), nil
		}},
		release: pinned.Release{Version: "1", URL: "https://x.example/1.tar.gz", Sum: hex.EncodeToString(sum[:])},
	}, &fetched
}

func (i *Installer) there(p string) bool {
	_, err := os.Lstat(i.Path(p))
	return err == nil
}

func TestEnsure(t *testing.T) {
	i, fetched := installer(t)
	shop := Project{Account: "shop", UID: 100001, Boxes: map[string]string{"anna@example.com": anna, "bert@example.com": bert}}
	blog := Project{Account: "blog", UID: 100002}
	for range 2 {
		if err := i.Ensure(t.Context(), []Project{shop, blog}); err != nil {
			t.Fatal(err)
		}
	}
	if *fetched != 1 {
		t.Errorf("downloaded %d times", *fetched)
	}
	for p, want := range map[string]bool{
		"/public_html/index.php": true, "/program/include/iniset.php": true, "/plugins/archive/archive.php": true, "/SQL/sqlite.initial.sql": true, "/plugins/filesystem_attachments/filesystem_attachments.php": true,
		"/config/config.inc.php": true, "/plugins/innkeeper/innkeeper.php": true, "/plugins/managesieve/config.inc.php": true, "/public_html/signon.php": true, "/program/js/innkeeper-signon.js": true,
		"/public_html/installer.php": false, "/installer": false, "/bin": false, "/plugins/enigma": false, "/SQL/mysql.initial.sql": false, "/temp": false, "/config/config.inc.php.sample": false,
	} {
		if i.there(code+p) != want {
			t.Errorf("%s is there: %t", p, !want)
		}
	}
	var s settings
	b, err := os.ReadFile(i.Path(ConfDir + "/shop.json"))
	if err != nil || json.Unmarshal(b, &s) != nil || s.Dir != "/var/lib/innkeeper/webmail/shop" || s.Tickets != "/run/innkeeper/webmail/shop" || len(s.Secret) != 32 || s.Boxes["anna@example.com"] != anna {
		t.Errorf("shop reads %s, %v", b, err)
	}
	for p, mode := range map[string]os.FileMode{
		DataDir: 0o711, DataDir + "/shop": 0o711, DataDir + "/shop/boxes": 0o700, DataDir + "/shop/sessions": 0o700, DataDir + "/shop/tmp": 0o700, RunDir: 0o711, RunDir + "/shop": 0o700, ConfDir: 0o711,
	} {
		if fi, err := os.Stat(i.Path(p)); err != nil || fi.Mode() != mode|os.ModeDir {
			t.Errorf("%s: %v, %v", p, fi, err)
		}
	}
	if fi, _ := os.Stat(i.Path(ConfDir + "/shop.json")); fi.Mode() != 0o640 {
		t.Errorf("the settings have mode %v", fi.Mode())
	}

	// A mailbox goes, and its settings with it. What is not a mailbox's stays, and a link
	// is not followed.
	boxes := i.Path(DataDir + "/shop/boxes")
	outside := filepath.Join(t.TempDir(), "kept")
	_ = os.WriteFile(outside, nil, 0o600)
	for _, n := range []string{anna + ".sqlite", anna + ".sqlite-wal", bert + ".sqlite", "other"} {
		_ = os.WriteFile(filepath.Join(boxes, n), nil, 0o600)
	}
	_ = os.Symlink(outside, filepath.Join(boxes, anna+".sqlite-shm"))
	delete(shop.Boxes, "anna@example.com")
	if err := i.Ensure(t.Context(), []Project{shop}); err != nil {
		t.Fatal(err)
	}
	var left []string
	list, _ := os.ReadDir(boxes)
	for _, e := range list {
		left = append(left, e.Name())
	}
	if !slices.Equal(left, []string{bert + ".sqlite", "other"}) {
		t.Errorf("left are %q", left)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error("a file outside is gone")
	}
	for _, p := range []string{DataDir + "/blog", RunDir + "/blog", ConfDir + "/blog.json"} {
		if i.there(p) {
			t.Errorf("%s is there without webmail", p)
		}
	}
	if err := i.Ensure(t.Context(), nil); err != nil || i.there(DataDir+"/shop") || !i.there(code) {
		t.Errorf("without any project: %v", err)
	}
	for _, p := range []Project{{Account: "../x", UID: 100001}, {Account: "shop", UID: 5}} {
		if err := i.Ensure(t.Context(), []Project{p}); err == nil {
			t.Errorf("%+v is a project", p)
		}
	}
}

func TestTickets(t *testing.T) {
	i, _ := installer(t)
	if err := i.Ensure(t.Context(), []Project{{Account: "shop", UID: 100001}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ticket, expires, err := i.Ticket("shop", 100001, "anna@example.com", "s3cret", now)
	if err != nil || !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(ticket) || expires.Sub(now) > TicketLifetime {
		t.Fatalf("%q until %v, %v", ticket, expires, err)
	}
	sum := sha256.Sum256([]byte(ticket))
	p := i.Path(RunDir + "/shop/" + hex.EncodeToString(sum[:]))
	var g grant
	b, err := os.ReadFile(p)
	if err != nil || json.Unmarshal(b, &g) != nil || g.User != "anna@example.com" || g.Password != "s3cret" || g.Expires != expires.Unix() || strings.Contains(string(b), ticket) {
		t.Errorf("the ticket's file: %s, %v", b, err)
	}
	if i.Sweep(now); !i.there(RunDir + "/shop/" + hex.EncodeToString(sum[:])) {
		t.Error("a new ticket is swept")
	}
	if i.Sweep(now.Add(2 * time.Minute)); i.there(RunDir + "/shop/" + hex.EncodeToString(sum[:])) {
		t.Error("an old ticket stays")
	}
	for _, p := range []Project{{"../shop", 100001, nil}, {"shop", 1, nil}, {"gone", 100003, nil}} {
		if _, _, err := i.Ticket(p.Account, p.UID, "a", "b", now); err == nil {
			t.Errorf("a ticket for %+v", p)
		}
	}
}

// TestPHP has PHP itself read our files, and take a ticket.
func TestPHP(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("no PHP here")
	}
	for _, f := range []string{"config.inc.php", "managesieve.inc.php", "signon.php", "ticket.php", "plugin/innkeeper.php", "plugin/rcube_db_innkeeper.php"} {
		if out, err := exec.Command(php, "-l", "files/"+f).CombinedOutput(); err != nil { //nolint:gosec // the test's own files
			t.Errorf("%s: %s", f, out)
		}
	}
	dir, script, now := t.TempDir(), filepath.Join(t.TempDir(), "ticket.php"), time.Now().Unix()
	if b, err := files.ReadFile("files/ticket.php"); err != nil || os.WriteFile(script, b, 0o600) != nil {
		t.Fatal(err)
	}
	take := func(ticket string) string {
		out, err := exec.Command(php, "-r", `require $argv[3]; $_POST["ticket"] = $argv[1]; $t = innkeeper_take_ticket($argv[2]); echo $t === null ? "none" : $t["user"];`, ticket, dir, script).CombinedOutput() //nolint:gosec // the test's own
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return string(out)
	}
	write := func(ticket string, expires int64) {
		b, _ := json.Marshal(grant{User: "anna@example.com", Password: "x", Expires: expires})
		sum := sha256.Sum256([]byte(ticket))
		if err := os.WriteFile(filepath.Join(dir, hex.EncodeToString(sum[:])), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	one, old := strings.Repeat("a", 43), strings.Repeat("b", 43)
	write(one, now+60)
	write(old, now-1)
	for _, step := range []struct{ ticket, want string }{{one, "anna@example.com"}, {one, "none"}, {old, "none"}, {"../../etc/passwd", "none"}, {"", "none"}} {
		if got := take(step.ticket); got != step.want {
			t.Errorf("ticket %q gives %s, want %s", step.ticket, got, step.want)
		}
	}
}

// TestDownloadPinned downloads Roundcube and checks its sum, when
// INNKEEPER_TEST_DOWNLOAD is set.
func TestDownloadPinned(t *testing.T) {
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(roundcube.Sum) || !strings.Contains(roundcube.URL, "/"+roundcube.Version+"/") {
		t.Errorf("release %+v", roundcube)
	}
	if os.Getenv("INNKEEPER_TEST_DOWNLOAD") == "" {
		t.Skip("INNKEEPER_TEST_DOWNLOAD is not set")
	}
	if _, err := (pinned.Files{}).Download(t.Context(), roundcube); err != nil {
		t.Error(err)
	}
}
