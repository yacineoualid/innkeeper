// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTryDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(root+"/home", 0o755); err != nil {
		t.Fatal(err)
	}
	same, err := tryDirectory(root, "/var/backups/innkeeper")
	if err != nil || !same {
		t.Fatalf("a new directory: %v, %v", same, err)
	}
	for name, want := range map[string]os.FileMode{"/var": 0o755, "/var/backups/innkeeper": 0o755, "/var/backups/innkeeper/" + marker: 0o644} {
		if fi, err := os.Stat(root + name); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v, %v", name, fi, err)
		}
	}
	if left, _ := filepath.Glob(root + "/var/backups/innkeeper/.innkeeper-try-*"); len(left) != 0 {
		t.Errorf("left %v", left)
	}
	if _, err := tryDirectory(root, "/var/backups/innkeeper"); err != nil {
		t.Errorf("again: %v", err)
	}

	write(t, root+"/srv/file", "", 0o644)
	if err := os.Symlink(root+"/srv", root+"/link"); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Mkdir(root+"/shared", 0o755), os.Chmod(root+"/shared", 0o777)); err != nil { //nolint:gosec // that is the point
		t.Fatal(err)
	}
	for dir, want := range map[string]string{
		"relative": "absolute path", "/": "absolute path", "/srv/../etc": "absolute path", "/srv/": "absolute path", "": "absolute path",
		"/home/alice/backups": "cannot go in /home", "/etc": "cannot go in /etc", "/var/lib/innkeeper/x": "cannot go in /var/lib", "/tmp/x": "cannot go in /tmp",
		"/srv/file": "not a directory", "/srv/file/x": "not a directory", "/link/x": "/link is a link", "/shared/x": "/shared can be changed by others",
	} {
		if _, err := tryDirectory(root, dir); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", dir, err, want)
		}
	}
	if os.Geteuid() == 0 {
		if err := errors.Join(os.Mkdir(root+"/theirs", 0o755), os.Chown(root+"/theirs", 1234, 1234)); err != nil { //nolint:gosec // as above
			t.Fatal(err)
		}
		if _, err := tryDirectory(root, "/theirs/x"); err == nil || !strings.Contains(err.Error(), "/theirs can be changed by others") {
			t.Errorf("another user's: %v", err)
		}
	}
}

// host is a Host whose file system is a temporary folder.
func host(t *testing.T) *Host {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(root+"/home", 0o755); err != nil {
		t.Fatal(err)
	}
	return &Host{
		Root: root, Now: time.Now, HTTP: http.DefaultClient,
		Owner: func() (int, int, error) { return 990, 989, nil },
		Chown: func(name string, uid, gid int) error {
			if uid != 990 || gid != 989 {
				return fmt.Errorf("%s would be %d:%d's", name, uid, gid)
			}
			return nil
		},
	}
}

func TestPrepareInADirectory(t *testing.T) {
	h := host(t)
	task := Task{ID: testID, Account: "alice", Keep: Keep{Days: 7}}
	place := Place{Directory: "/mnt/disk"}
	prepare := func() error {
		return h.Prepare(task, place, testRepository, testPassword, []byte(`{"format":1}`), ServerFacts{UID: 100001, IDBase: 1000000000})
	}
	// A disk that is not mounted has no marker, and nothing is written to the
	// folder that it would be mounted on.
	if err := os.MkdirAll(h.Root+"/mnt/disk", 0o755); err != nil { //nolint:gosec // as a mount's folder is
		t.Fatal(err)
	}
	if err := prepare(); err == nil || !strings.Contains(err.Error(), "not mounted") {
		t.Fatalf("without the marker: %v", err)
	}
	if left, _ := os.ReadDir(h.Root + "/mnt/disk"); len(left) != 0 {
		t.Errorf("left %v", left)
	}
	if _, err := h.Try(t.Context(), place); err != nil {
		t.Fatal(err)
	}
	if err := prepare(); err != nil {
		t.Fatal(err)
	}
	dir := h.Root + Dir + "/alice"
	if to, err := os.Readlink(dir + "/repository"); err != nil || to != h.Root+"/mnt/disk/projects/"+testRepository {
		t.Errorf("the repository is at %s, %v", to, err)
	}
	for name, want := range map[string]string{
		"password": testPassword, "s3": "", "config/project.json": `{"format":1}`, "config/server.json": `{"format":1,"uid":100001,"id_base":1000000000}`,
		"task": `{"id":"` + testID + `","account":"alice","repository":"/repository","keep":{"days":7,"weeks":0,"months":0}}`,
	} {
		b, err := os.ReadFile(dir + "/" + name)
		if err != nil || string(b) != want {
			t.Errorf("%s: %s, %v", name, b, err)
		}
	}
	for _, name := range []string{"", "/out", "/config", "/task", "/password", "/s3"} {
		if fi, err := os.Stat(dir + name); err != nil || fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s: %v, %v", name, fi.Mode(), err)
		}
	}
	if fi, err := os.Stat(h.Root + "/mnt/disk/projects/" + testRepository); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the repository: %v, %v", fi, err)
	}

	// The service's result is read for its own backup only, and never through
	// a link.
	if r, err := h.Result("alice", testID); r != nil || err != nil {
		t.Errorf("no result yet: %v, %v", r, err)
	}
	write(t, dir+"/out/result.json", `{"id":"`+testRepository+`","snapshot":"x"}`, 0o600)
	if r, err := h.Result("alice", testID); r != nil || err != nil {
		t.Errorf("another's result: %v, %v", r, err)
	}
	write(t, dir+"/out/result.json", `{"id":"`+testID+`","snapshot":"x"}`, 0o600)
	if r, err := h.Result("alice", testID); err != nil || r == nil || r.Snapshot != "x" {
		t.Errorf("the result: %v, %v", r, err)
	}
	if err := errors.Join(os.Rename(dir+"/out/result.json", dir+"/real"), os.Symlink(dir+"/real", dir+"/out/result.json")); err != nil {
		t.Fatal(err)
	}
	if r, err := h.Result("alice", testID); err == nil {
		t.Errorf("through a link: %v", r)
	}

	if err := h.Forget("alice"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"task", "password", "s3", "config", "repository"} {
		if _, err := os.Lstat(dir + "/" + name); err == nil {
			t.Errorf("%s stayed", name)
		}
	}
	if _, err := os.Stat(h.Root + "/mnt/disk/projects/" + testRepository); err != nil {
		t.Errorf("the backups went: %v", err)
	}
	// A new one starts with nothing of the last.
	if err := prepare(); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir + "/out"); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

func TestPrepareInABucket(t *testing.T) {
	for _, name := range []string{"https_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(name, "")
	}
	t.Setenv("HTTPS_PROXY", "http://proxy.example:3128")
	h := host(t)
	s3 := &S3{Endpoint: "https://s3.example.com/", Region: "eu-1", Bucket: "backups", KeyID: "AK1", Key: "s3cr/et+="}
	if err := h.Prepare(Task{ID: testID, Account: "alice"}, Place{S3: s3}, testRepository, testPassword, []byte("{}"), ServerFacts{}); err != nil {
		t.Fatal(err)
	}
	dir := h.Root + Dir + "/alice"
	b, _ := os.ReadFile(dir + "/task")
	if s := string(b); !strings.Contains(s, `"repository":"s3:https://s3.example.com/backups/innkeeper/projects/`+testRepository+`","region":"eu-1"`) || !strings.Contains(s, `"proxy":["HTTPS_PROXY=http://proxy.example:3128"]`) || strings.Contains(s, "s3cr") {
		t.Errorf("task %s", s)
	}
	if b, _ := os.ReadFile(dir + "/s3"); string(b) != "[default]\naws_access_key_id = AK1\naws_secret_access_key = s3cr/et+=\n" {
		t.Errorf("credentials %s", b)
	}
	if _, err := os.Lstat(dir + "/repository"); err == nil {
		t.Error("a bucket has a link")
	}
	for name, bad := range map[string]S3{
		"http":              {Endpoint: "http://s3.example.com", Bucket: "backups", KeyID: "a", Key: "b"},
		"a path":            {Endpoint: "https://s3.example.com/x", Bucket: "backups", KeyID: "a", Key: "b"},
		"a password in it":  {Endpoint: "https://a:b@s3.example.com", Bucket: "backups", KeyID: "a", Key: "b"},
		"a bucket's name":   {Endpoint: "https://s3.example.com", Bucket: "../x", KeyID: "a", Key: "b"},
		"a line in the key": {Endpoint: "https://s3.example.com", Bucket: "backups", KeyID: "a", Key: "b\nregion = x"},
		"no key":            {Endpoint: "https://s3.example.com", Bucket: "backups"},
		"a region":          {Endpoint: "https://s3.example.com", Region: "x y", Bucket: "backups", KeyID: "a", Key: "b"},
	} {
		if err := h.Prepare(Task{ID: testID, Account: "alice"}, Place{S3: &bad}, testRepository, testPassword, nil, ServerFacts{}); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestCheck(t *testing.T) {
	keep := Keep{Days: 7, Weeks: 4, Months: 6}
	if err := Check(testID, "alice", testRepository, testPassword, keep, 10); err != nil {
		t.Error(err)
	}
	for name, err := range map[string]error{
		"ID":         Check("../x", "alice", testRepository, testPassword, keep, 0),
		"ID's form":  Check(strings.ToUpper(testID), "alice", testRepository, testPassword, keep, 0),
		"account":    Check(testID, "../x", testRepository, testPassword, keep, 0),
		"repository": Check(testID, "alice", "x", testPassword, keep, 0),
		"password":   Check(testID, "alice", testRepository, "short", keep, 0),
		"no days":    Check(testID, "alice", testRepository, testPassword, Keep{Weeks: 4}, 0),
		"part":       Check(testID, "alice", testRepository, testPassword, keep, 11),
	} {
		if err == nil {
			t.Errorf("a bad %s was taken", name)
		}
	}
}

// bucket is a small S3 server.
type bucket struct {
	objects    map[string]string
	versioning string // the answer to ?versioning, or "" to refuse
	region     string
	refuse     string // a method it refuses
	signed     []string
	// page is how many files a list has at most, and deleted what was deleted,
	// in order.
	page    int
	deleted []string
}

// oneRequest has the small servers answer one request at a time.
var oneRequest sync.Mutex

func (b *bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	oneRequest.Lock()
	defer oneRequest.Unlock()
	fail := func(status int, code, more string) {
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, "<?xml version=\"1.0\"?><Error><Code>%s</Code><Message>no</Message>%s</Error>", code, more)
	}
	auth := r.Header.Get("Authorization")
	b.signed = append(b.signed, auth)
	switch key, ok := strings.CutPrefix(r.URL.Path, "/backups/"); {
	case !ok:
		fail(404, "NoSuchBucket", "")
	case b.region != "" && !strings.Contains(auth, "/"+b.region+"/s3/"):
		fail(400, "AuthorizationHeaderMalformed", "<Region>"+b.region+"</Region>")
	case r.Method == b.refuse:
		fail(403, "AccessDenied", "")
	case r.URL.Query().Get("list-type") == "2":
		_, _ = io.WriteString(w, `<?xml version="1.0"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
		n := 0
		for _, name := range slices.Sorted(maps.Keys(b.objects)) {
			if strings.HasPrefix(name, r.URL.Query().Get("prefix")) && n < b.page {
				_, _ = fmt.Fprintf(w, "<Contents><Key>%s</Key><Size>1</Size></Contents>", name)
				n++
			}
		}
		_, _ = io.WriteString(w, "</ListBucketResult>")
	case r.URL.RawQuery != "":
		if b.versioning == "" {
			fail(403, "AccessDenied", "")
			return
		}
		_, _ = io.WriteString(w, b.versioning)
	case r.Method == http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		b.objects[key] = string(body)
	case r.Method == http.MethodDelete:
		delete(b.objects, key)
		b.deleted = append(b.deleted, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		_, _ = io.WriteString(w, b.objects[key])
	}
}

func TestTryBucket(t *testing.T) {
	const enabled = `<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>Enabled</Status></VersioningConfiguration>`
	const never = `<?xml version="1.0"?><VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"/>`
	yes, no := true, false
	for name, tc := range map[string]struct {
		b      bucket
		region string
		kept   *bool
		want   string
	}{
		"keeps old versions": {b: bucket{versioning: enabled}, kept: &yes},
		"does not":           {b: bucket{versioning: never}, kept: &no},
		"does not say":       {},
		"names its region":   {b: bucket{region: "eu-7"}},
		"the wrong region":   {b: bucket{region: "eu-7"}, region: "eu-1", want: "the bucket is in the region eu-7"},
		"no writing":         {b: bucket{refuse: http.MethodPut}, want: "a file cannot be written there: the access key may not do that in this bucket"},
		"no reading":         {b: bucket{refuse: http.MethodGet}, want: "cannot be read back"},
		"no deleting":        {b: bucket{refuse: http.MethodDelete}, want: "a file cannot be deleted there"},
	} {
		tc.b.objects = map[string]string{}
		srv := httptest.NewTLSServer(&tc.b)
		h := host(t)
		h.HTTP = srv.Client()
		found, err := h.Try(t.Context(), Place{S3: &S3{Endpoint: srv.URL, Region: tc.region, Bucket: "backups", KeyID: "AK1", Key: "secret"}})
		srv.Close()
		if tc.want != "" {
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err != nil || (found.KeepsOldVersions == nil) != (tc.kept == nil) || tc.kept != nil && *found.KeepsOldVersions != *tc.kept {
			t.Errorf("%s: %+v, %v", name, found, err)
		}
		if len(tc.b.objects) != 0 {
			t.Errorf("%s: left %v", name, tc.b.objects)
		}
	}
	// A server with another certificate, and one that does not answer.
	srv := httptest.NewUnstartedServer(&bucket{})
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()
	h := host(t)
	h.HTTP = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}}
	p := Place{S3: &S3{Endpoint: srv.URL, Bucket: "backups", KeyID: "AK1", Key: "secret"}}
	if _, err := h.Try(t.Context(), p); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("an unknown certificate: %v", err)
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := h.Try(ctx, p); err == nil || !strings.Contains(err.Error(), "did not answer within 25 seconds") {
		t.Errorf("no answer: %v", err)
	}
}

// TestSignature checks the signature against the example in Amazon's
// documentation of Signature Version 4 for S3, "GET Bucket Lifecycle".
func TestSignature(t *testing.T) {
	c := &s3Client{
		s:   S3{Region: "us-east-1", KeyID: "AKIAIOSFODNN7EXAMPLE", Key: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"},
		now: func() time.Time { return time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC) },
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://examplebucket.s3.amazonaws.com/?lifecycle=", nil)
	if err != nil {
		t.Fatal(err)
	}
	c.sign(req, nil)
	const want = "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, SignedHeaders=host;x-amz-content-sha256;x-amz-date, " +
		"Signature=fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543"
	if got := req.Header.Get("Authorization"); got != want {
		t.Errorf("signature %s", got)
	}
	if h := req.Header.Get("X-Amz-Content-Sha256"); h != hex.EncodeToString([]byte("\xe3\xb0\xc4\x42\x98\xfc\x1c\x14\x9a\xfb\xf4\xc8\x99\x6f\xb9\x24\x27\xae\x41\xe4\x64\x9b\x93\x4c\xa4\x95\x99\x1b\x78\x52\xb8\x55")) {
		t.Errorf("hash %s", h)
	}
}
