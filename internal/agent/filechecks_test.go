// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/filecheck"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/scan"
)

const badPHP = `<?php eval($_POST["x"]);`

// aCheck is a file check of the account shop, whose home is a folder.
func aCheck(t *testing.T) (c *fileChecks, home string, clock *time.Time, reported *int) {
	t.Helper()
	f, home, _, clock := testFiles(t)
	reported = new(int)
	c = &fileChecks{
		files: f, objects: f.objects, requeue: func(kind, _ string) {
			if kind == account.Kind {
				*reported++
			}
		},
		works: func() bool { return true }, now: func() time.Time { return *clock }, log: slog.New(slog.DiscardHandler), wake: make(chan struct{}, 1),
	}
	c.host = &filecheck.Host{
		Root: t.TempDir(), Owner: func() (int, int, error) { return os.Getuid(), os.Getgid(), nil }, Chown: func(string, int, int) error { return nil }, Now: c.now,
		HTTP: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("no way there") })},
	}
	// The service, without its sandbox.
	c.host.Start = func(ctx context.Context, acct string) error {
		dir := filepath.Join(c.host.Root, filecheck.Dir, acct)
		step, err := os.ReadFile(filepath.Join(dir, scan.TaskFile)) //nolint:gosec // the test's own
		if err != nil {
			return err
		}
		h, err := scan.OpenHome(home)
		if err != nil {
			return err
		}
		defer func() { _ = h.Close() }()
		var answer any
		name := scan.FoundFile
		if string(step) == scan.StepFind {
			answer = scan.Find(h)
		} else {
			name = scan.ReportFile
			o := scan.Options{Originals: map[string]*scan.Original{}, Now: c.now}
			for _, i := range scan.Items(scan.Find(h)) {
				if l, err := os.Open(filepath.Join(c.host.Root, filecheck.Dir, ".originals", i.Key()+".json")); err == nil { //nolint:gosec // as above
					o.Originals[i.Key()], _ = scan.ReadOriginal(l)
					_ = l.Close()
				}
			}
			if answer, err = scan.Look(ctx, h, o); err != nil {
				return err
			}
		}
		b, err := json.Marshal(answer)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "out", name), b, 0o600)
	}
	return c, home, clock, reported
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func inHome(t *testing.T, home, name, content string) string {
	t.Helper()
	p := filepath.Join(home, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // as in a home
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil { //nolint:gosec // as in a home
		t.Fatal(err)
	}
	return p
}

func sumOf(content string) string {
	s := sha256.Sum256([]byte(content))
	return hex.EncodeToString(s[:])
}

func (c *fileChecks) ask(t *testing.T, req *agentv1.AgentRequest) *agentv1.AgentResponse {
	t.Helper()
	resp, ok := c.answer(t.Context(), req)
	if !ok {
		t.Fatal("it does not know the request")
	}
	return resp
}

func TestFileCheckWhen(t *testing.T) {
	c, _, clock, _ := aCheck(t)
	at := func(day, hour int) { *clock = time.Date(2026, 12, day, hour, 0, 0, 0, time.Local) }
	who := func() string { a, _ := c.next(); return a }
	at(1, 14)
	if got := who(); got != "" {
		t.Errorf("by day, for the first time: %q", got)
	}
	at(2, 2)
	if got := who(); got != "shop" {
		t.Errorf("at night: %q", got)
	}
	c.look(t.Context(), "shop", "id")
	at(2, 5)
	if got := who(); got != "" {
		t.Errorf("again in the same night: %q", got)
	}
	at(4, 1)
	if got := who(); got != "shop" {
		t.Errorf("the next night: %q", got)
	}
	at(3, 12)
	if got := who(); got != "" {
		t.Errorf("the next day: %q", got)
	}
	at(5, 12)
	if got := who(); got != "shop" {
		t.Errorf("after two nights without: %q", got)
	}
	// After a restart, it is known still.
	c.states = nil
	at(2, 5)
	if got := who(); got != "" {
		t.Errorf("after a restart: %q", got)
	}
	// Those of a new customer, every hour of the day (ADR-0052, decision 11).
	objects := c.objects
	c.objects = func(kind string) []*agentv1.DesiredObject {
		all := objects(kind)
		for i, o := range all {
			all[i] = proto.CloneOf(o)
			all[i].GetAccount().Closely = true
		}
		return all
	}
	at(6, 12)
	c.look(t.Context(), "shop", "id")
	*clock = clock.Add(lookClosely - time.Minute)
	if got := who(); got != "" {
		t.Errorf("closely, within the hour: %q", got)
	}
	*clock = clock.Add(time.Minute)
	if got := who(); got != "shop" {
		t.Errorf("closely, after an hour: %q", got)
	}
	c.look(t.Context(), "shop", "id")
	c.objects = objects
	// Somebody asks.
	c.ask(t, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartFileCheck{StartFileCheck: &agentv1.StartFileCheckRequest{Account: "shop"}}})
	if got := who(); got != "shop" || who() != "" {
		t.Errorf("when somebody asks: %q", got)
	}
	if e := c.ask(t, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartFileCheck{StartFileCheck: &agentv1.StartFileCheckRequest{Account: "other"}}}).GetError(); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("another's: %v", e)
	}
}

func TestFileCheckReport(t *testing.T) {
	c, home, clock, reported := aCheck(t)
	if c.report("shop") != nil {
		t.Error("a report before the first look")
	}
	bad := inHome(t, home, "sites/a/public/x.php", badPHP)
	inHome(t, home, "sites/a/public/wp-includes/version.php", "<?php\n$wp_version = '7.1';")
	inHome(t, home, "sites/a/public/wp-content/plugins/tulip/tulip.php", "<?php /* Plugin Name: Tulip\nVersion: 1.2 */")
	c.look(t.Context(), "shop", "id")
	r := c.report("shop")
	if len(r.GetFindings()) != 1 || r.GetRunning() || r.GetProblem() != "" || *reported != 2 || r.GetFiles() != 3 || !r.GetLookedAt().AsTime().Equal(clock.UTC()) {
		t.Fatalf("%v, told %d times", r, *reported)
	}
	f := r.GetFindings()[0]
	if f.GetPath() != "sites/a/public/x.php" || f.GetKind() != agentv1.FileFindingKind_FILE_FINDING_KIND_HARMFUL || !slices.Equal(f.GetSigns(), []agentv1.FileSign{agentv1.FileSign_FILE_SIGN_RUNS_REQUEST}) || f.GetSha256() != sumOf(badPHP) {
		t.Errorf("%v", f)
	}
	if i := r.GetItems(); len(i) != 2 || i[1].GetSlug() != "tulip" || i[1].GetRoot() != "sites/a/public" || i[1].GetCompared() {
		t.Errorf("%v", i)
	}

	// One that fails keeps what is known.
	works := c.host.Start
	c.host.Start = func(context.Context, string) error { return errors.New("no") }
	c.look(t.Context(), "shop", "id")
	if r = c.report("shop"); r.GetProblem() == "" || len(r.GetFindings()) != 1 {
		t.Errorf("after one that failed: %v", r)
	}
	c.host.Start = works

	// What the service says is not believed.
	c.mu.Lock()
	c.state("shop").Report.Findings = []scan.Finding{
		{Path: "a", Kind: "odd", SHA256: sumOf("")},
		{Path: "a", Kind: scan.Harmful, SHA256: "../x"},
		{Path: "", Kind: scan.Harmful, SHA256: sumOf("")},
		{Path: "a", Kind: scan.Harmful, SHA256: sumOf(""), Of: strings.Repeat("x", 5000), Size: -1},
	}
	for range 199 {
		c.state("shop").Report.Findings = append(c.state("shop").Report.Findings, scan.Finding{Path: strings.Repeat("d/", 511), Kind: scan.Harmful, SHA256: sumOf("")})
	}
	c.mu.Unlock()
	r = c.report("shop")
	if n := proto.Size(r); n > 200<<10 || r.GetMore() == 0 || len(r.GetFindings()[0].GetOf()) > 160 {
		t.Errorf("a report of %d bytes with %d findings and %d more", n, len(r.GetFindings()), r.GetMore())
	}

	if err := c.forget("shop"); err != nil || c.report("shop") != nil {
		t.Errorf("after the project went: %v", err)
	}
	_ = bad
}

func TestFileCheckAside(t *testing.T) {
	c, home, _, _ := aCheck(t)
	const name = "sites/a/public/x/y.php"
	bad := inHome(t, home, name, badPHP)
	c.look(t.Context(), "shop", "id")
	aside := func(p, sum string) *agentv1.AgentResponse {
		return c.ask(t, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_SetFileAside{SetFileAside: &agentv1.SetFileAsideRequest{Account: "shop", Path: p, Sha256: sum}}})
	}
	list := func() []*agentv1.FileAside {
		return c.ask(t, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ListFilesAside{ListFilesAside: &agentv1.ListFilesAsideRequest{Account: "shop"}}}).GetListFilesAside().GetFiles()
	}
	back := func(id string) *agentv1.AgentResponse {
		return c.ask(t, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_PutFileBack{PutFileBack: &agentv1.PutFileBackRequest{Account: "shop", Id: id}}})
	}
	// Only what is on the list, as it is there.
	for _, p := range []string{"sites/a/public/other.php", "../shop/" + name, "/etc/passwd", "", name + "/."} {
		if aside(p, sumOf(badPHP)).GetError() == nil {
			t.Errorf("%q is set aside", p)
		}
	}
	if err := os.WriteFile(bad, []byte("<?php echo 1;"), 0o600); err != nil {
		t.Fatal(err)
	}
	if e := aside(name, sumOf(badPHP)).GetError(); !strings.Contains(e.GetMessage(), "changed since") || len(list()) != 0 {
		t.Errorf("a file that changed since: %v, %v", e, list())
	}

	// The rights are taken away, as those who break in do.
	if err := errors.Join(os.WriteFile(bad, []byte(badPHP), 0o600), os.Chmod(bad, 0), os.Chmod(filepath.Dir(bad), 0o500)); err != nil { //nolint:gosec // that is the trick
		t.Fatal(err)
	}
	if resp := aside(name, sumOf(badPHP)); resp.GetError() != nil {
		t.Fatalf("%v", resp.GetError())
	}
	if _, err := os.Lstat(bad); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the file is there: %v", err)
	}
	if fi, _ := os.Stat(filepath.Dir(bad)); fi.Mode().Perm() != 0o500 {
		t.Errorf("the folder has %v", fi.Mode())
	}
	if len(c.report("shop").GetFindings()) != 0 {
		t.Error("it is on the list still")
	}
	files := list()
	if len(files) != 1 || files[0].GetPath() != name || !files[0].GetDeletedAt().AsTime().Equal(files[0].GetAt().AsTime().Add(filecheck.AsideFor)) {
		t.Fatalf("%v", files)
	}

	// And back, but over nothing.
	if err := os.Chmod(filepath.Dir(bad), 0o755); err != nil { //nolint:gosec // as in a home
		t.Fatal(err)
	}
	inHome(t, home, name, "new")
	if e := back(files[0].GetId()).GetError(); !strings.Contains(e.GetMessage(), "already") {
		t.Errorf("over another: %v", e)
	}
	if err := os.RemoveAll(filepath.Dir(bad)); err != nil {
		t.Fatal(err)
	}
	if resp := back(files[0].GetId()); resp.GetPutFileBack().GetPath() != name {
		t.Fatalf("%v", resp)
	}
	if err := os.Chmod(bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(bad); err != nil || string(b) != badPHP || len(list()) != 0 { //nolint:gosec // the test's own
		t.Errorf("%q, %v, %v", b, err, list())
	}
	if back(files[0].GetId()).GetError() == nil {
		t.Error("it is put back twice")
	}

	// A link in its place leads nowhere.
	c.look(t.Context(), "shop", "id")
	secret := filepath.Join(t.TempDir(), "secret")
	if err := errors.Join(os.WriteFile(secret, []byte(badPHP), 0o600), os.Remove(bad), os.Symlink(secret, bad)); err != nil {
		t.Fatal(err)
	}
	if e := aside(name, sumOf(badPHP)).GetError(); e == nil || len(list()) != 0 {
		t.Errorf("through a link: %v", e)
	}
}

func TestFileCheckOriginal(t *testing.T) {
	c, home, _, _ := aCheck(t)
	const head, theirs = "<?php /* Plugin Name: Tulip\nVersion: 1.2 */", "<?php function tulip() {}"
	const folder = "sites/a/public/wp-content/plugins/tulip/"
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	for name, content := range map[string]string{"tulip/tulip.php": head, "tulip/lib.php": theirs} {
		f, err := w.Create(name)
		if err == nil {
			_, err = io.WriteString(f, content)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	c.host.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		body := `{"version":"1.3"}`
		switch {
		case strings.Contains(r.URL.Path, "plugin-checksums/tulip/1.2.json"):
			body = `{"files":{"tulip.php":{"sha256":"` + sumOf(head) + `"},"lib.php":{"sha256":"` + sumOf(theirs) + `"}}}`
		case strings.HasSuffix(r.URL.Path, "plugin/tulip.1.2.zip"):
			body = z.String()
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	inHome(t, home, "sites/a/public/wp-includes/version.php", "<?php\n$wp_version = '7.1';")
	inHome(t, home, folder+"tulip.php", head)
	lib := inHome(t, home, folder+"lib.php", badPHP)
	inHome(t, home, folder+"more.php", badPHP)
	if err := os.Chmod(lib, 0o444); err != nil {
		t.Fatal(err)
	}
	c.look(t.Context(), "shop", "id")
	r := c.report("shop")
	if len(r.GetFindings()) != 2 || !r.GetFindings()[0].GetOriginal() || r.GetFindings()[1].GetOriginal() || !r.GetItems()[1].GetCompared() || r.GetItems()[1].GetNewest() != "1.3" {
		t.Fatalf("%v", r)
	}
	original := func(p string) *agentv1.AgentResponse {
		return c.ask(t, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_PutOriginalBack{PutOriginalBack: &agentv1.PutOriginalBackRequest{Account: "shop", Path: p, Sha256: sumOf(badPHP)}}})
	}
	if original(folder+"more.php").GetError() == nil {
		t.Error("an original of what they never had")
	}
	resp := original(folder + "lib.php")
	if resp.GetPutOriginalBack().GetFile().GetSha256() != sumOf(badPHP) {
		t.Fatalf("%v", resp)
	}
	if b, err := os.ReadFile(lib); err != nil || string(b) != theirs { //nolint:gosec // the test's own
		t.Errorf("%q, %v", b, err)
	}
	c.look(t.Context(), "shop", "id")
	if f := c.report("shop").GetFindings(); len(f) != 1 || f[0].GetPath() != folder+"more.php" {
		t.Errorf("then: %v", f)
	}
}
