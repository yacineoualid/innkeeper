// SPDX-License-Identifier: AGPL-3.0-only

package bucket

import (
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/bucket/buckettest"
)

// TestSignature checks the signature against the examples in Amazon's documentation of Signature Version 4
// for S3: "GET Bucket Lifecycle", and the same with a header of ours, whose signature a second program made.
func TestSignature(t *testing.T) {
	c := &Client{
		Bucket: Bucket{Region: "us-east-1", KeyID: "AKIAIOSFODNN7EXAMPLE", Key: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"},
		Now:    func() time.Time { return time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC) },
	}
	for _, tc := range []struct{ what, contentType, signed, want string }{
		{"the example", "", "host;x-amz-content-sha256;x-amz-date", "fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543"},
		{"with a type", "text/html; charset=utf-8", "content-type;host;x-amz-content-sha256;x-amz-date", "1b99e6c2ec68f8bba731a8c567caaca4136e4002e3a0a80d306530792ae5e824"},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://examplebucket.s3.amazonaws.com/?lifecycle=", nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.contentType != "" {
			req.Header.Set("Content-Type", tc.contentType)
		}
		c.sign(req, nil)
		want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, SignedHeaders=" + tc.signed + ", Signature=" + tc.want
		if got := req.Header.Get("Authorization"); got != want {
			t.Errorf("%s: signature %s", tc.what, got)
		}
		if h := req.Header.Get("X-Amz-Content-Sha256"); h != hex.EncodeToString([]byte("\xe3\xb0\xc4\x42\x98\xfc\x1c\x14\x9a\xfb\xf4\xc8\x99\x6f\xb9\x24\x27\xae\x41\xe4\x64\x9b\x93\x4c\xa4\x95\x99\x1b\x78\x52\xb8\x55")) {
			t.Errorf("%s: hash %s", tc.what, h)
		}
	}
}

func TestClient(t *testing.T) {
	st := &buckettest.Storage{Name: "tulips"}
	srv := httptest.NewTLSServer(st)
	defer srv.Close()
	c := &Client{Bucket: Bucket{Endpoint: srv.URL, Name: "tulips", KeyID: "AK1", Key: "secret"}, HTTP: srv.Client(), Now: time.Now, Agent: "somebody"}
	for _, name := range []string{"a/1", "a/2", "b"} {
		if err := c.Put(t.Context(), name, []byte("text of "+name), "text/plain", "no-cache"); err != nil {
			t.Fatal(err)
		}
	}
	if f := st.File("a/1"); f.Body != "text of a/1" || f.Type != "text/plain" || f.Cache != "no-cache" || st.Agent() != "somebody" {
		t.Errorf("written: %+v, by %q", f, st.Agent())
	}
	if got, err := c.Get(t.Context(), "b", ""); err != nil || string(got) != "text of b" {
		t.Errorf("read: %q, %v", got, err)
	}
	if got, err := c.List(t.Context(), "a/", 1000); err != nil || !slices.Equal(got, []string{"a/1", "a/2"}) {
		t.Errorf("list: %v, %v", got, err)
	}
	if got, err := c.List(t.Context(), "a/", 1); err != nil || !slices.Equal(got, []string{"a/1"}) {
		t.Errorf("the first one: %v, %v", got, err)
	}
	if err := c.Delete(t.Context(), "b"); err != nil || st.File("b").Body != "" {
		t.Errorf("delete: %v", err)
	}
	_, err := c.Get(t.Context(), "b", "")
	if refused := (*Error)(nil); err == nil || !strings.Contains(err.Error(), "NoSuchKey") || !errors.As(err, &refused) || refused.Status != http.StatusNotFound {
		t.Errorf("one that is not there: %v", err)
	}
}
