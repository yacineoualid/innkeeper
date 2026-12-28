// SPDX-License-Identifier: AGPL-3.0-only

// Package bucket sends the few requests that Innkeeper itself makes to S3-compatible storage, signed with
// AWS's Signature Version 4: the agent tries places for backups, and deletes old ones there (ADR-0028), and
// the control plane puts the status page into one (ADR-0055). restic has a client of its own.
package bucket

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Bucket is one, with a key for it.
type Bucket struct {
	// Endpoint is an https URL, without a path.
	Endpoint string
	// Region is empty to have the storage name it.
	Region, Name, KeyID, Key string
}

var (
	nameForm   = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	regionForm = regexp.MustCompile(`^[a-z0-9-]{0,64}$`)
	// keyForm leaves out what could end the value in restic's file with the key.
	keyForm = regexp.MustCompile(`^[A-Za-z0-9/+=._~:@-]{1,512}$`)
)

// Check says what is wrong with it, before anybody is asked.
func (b Bucket) Check() error {
	u, err := url.Parse(b.Endpoint)
	switch {
	case err != nil || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "":
		return errors.New("the endpoint must be an address such as https://s3.eu-central-1.amazonaws.com, without a path")
	case u.Scheme != "https":
		return errors.New("the endpoint must start with https://, so that nobody on the way sees the key")
	case !nameForm.MatchString(b.Name):
		return errors.New("the bucket's name is not valid")
	case !regionForm.MatchString(b.Region):
		return errors.New("the region is not valid")
	case !keyForm.MatchString(b.KeyID) || !keyForm.MatchString(b.Key):
		return errors.New("the access key has characters that no storage gives out: copy it again")
	}
	return nil
}

// Client asks for one bucket. A copy of it can learn the region by itself, so several can work at once.
type Client struct {
	Bucket Bucket
	HTTP   *http.Client
	Now    func() time.Time
	// Agent is what it calls itself.
	Agent string
}

// Error is what the storage answers when it refuses.
type Error struct {
	Status  int    `xml:"-"`
	Code    string `xml:"Code"`
	Message string `xml:"Message"`
	Region  string `xml:"Region"`
}

func (e *Error) Error() string {
	switch e.Code {
	case "NoSuchBucket":
		return "there is no such bucket"
	case "InvalidAccessKeyId":
		return "the storage does not know the access key"
	case "SignatureDoesNotMatch":
		return "the secret key is not the access key's"
	case "AccessDenied":
		return "the access key may not do that in this bucket"
	case "":
		return fmt.Sprintf("the storage answered %d %s", e.Status, http.StatusText(e.Status))
	}
	m := strings.ToValidUTF8(strings.Join(strings.Fields(e.Message), " "), "?")
	if len(m) > 200 {
		m = strings.ToValidUTF8(m[:200], "") + "…"
	}
	return strings.TrimSuffix("the storage answered "+e.Code+": "+m, ": ")
}

// Get reads a file, or with a query and without a key something about the bucket.
func (c *Client) Get(ctx context.Context, key, query string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, key, query, nil, nil)
}

// Put writes a file. What it is, and how long others may keep it, can be empty.
func (c *Client) Put(ctx context.Context, key string, body []byte, contentType, cacheControl string) error {
	h := http.Header{}
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	if cacheControl != "" {
		h.Set("Cache-Control", cacheControl)
	}
	_, err := c.do(ctx, http.MethodPut, key, "", h, body)
	return err
}

// Delete deletes a file. If there is none, that is no error.
func (c *Client) Delete(ctx context.Context, key string) error {
	_, err := c.do(ctx, http.MethodDelete, key, "", nil, nil)
	return err
}

// List returns the first files whose names begin with a prefix: at most so many, and never more than 1,000.
func (c *Client) List(ctx context.Context, prefix string, most int) ([]string, error) {
	b, err := c.Get(ctx, "", fmt.Sprintf("list-type=2&max-keys=%d&prefix=%s", most, url.QueryEscape(prefix)))
	if err != nil {
		return nil, err
	}
	var found struct {
		XMLName  xml.Name `xml:"ListBucketResult"`
		Contents []struct {
			Key string `xml:"Key"`
		} `xml:"Contents"`
	}
	if err := xml.Unmarshal(b, &found); err != nil {
		return nil, errors.New("the storage's answer is not a list of files")
	}
	names := make([]string, 0, len(found.Contents))
	for _, f := range found.Contents {
		names = append(names, f.Key)
	}
	return names, nil
}

func (c *Client) do(ctx context.Context, method, key, query string, h http.Header, body []byte) ([]byte, error) {
	b, err := c.once(ctx, method, key, query, h, body)
	// Without a region, or with a wrong one, the storage says which it is.
	var refused *Error
	if errors.As(err, &refused) && refused.Region != "" && refused.Region != c.region() && regionForm.MatchString(refused.Region) {
		if c.Bucket.Region != "" {
			return nil, fmt.Errorf("the bucket is in the region %s", refused.Region)
		}
		c.Bucket.Region = refused.Region
		return c.once(ctx, method, key, query, h, body)
	}
	return b, err
}

func (c *Client) region() string {
	if c.Bucket.Region != "" {
		return c.Bucket.Region
	}
	return "us-east-1"
}

// maxAnswer is more than any answer has: a list of 1,000 files is the longest.
const maxAnswer = 4 << 20

func (c *Client) once(ctx context.Context, method, key, query string, h http.Header, body []byte) ([]byte, error) {
	u, err := url.Parse(c.Bucket.Endpoint)
	if err != nil {
		return nil, err
	}
	// Amazon wants the bucket in the host's name; the others take it in the
	// path, as restic does.
	u.Path = "/" + c.Bucket.Name + "/" + key
	if strings.HasSuffix(u.Hostname(), ".amazonaws.com") {
		u.Host, u.Path = c.Bucket.Name+"."+u.Host, "/"+key
	}
	u.RawQuery = query
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if h != nil {
		req.Header = h.Clone()
	}
	req.Header.Set("User-Agent", c.Agent)
	c.sign(req, body)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // without the address, which the caller names
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		refused := &Error{Status: resp.StatusCode}
		_ = xml.Unmarshal(got, refused)
		return nil, refused
	}
	return got, nil
}

// sign adds the headers of Signature Version 4. The keys used here need no
// escaping, and the queries are escaped and in order.
func (c *Client) sign(req *http.Request, body []byte) {
	at := c.Now().UTC()
	stamp, day := at.Format("20060102T150405Z"), at.Format("20060102")
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", hash)
	signed := "host;x-amz-content-sha256;x-amz-date"
	lines := []string{"host:" + req.URL.Host, "x-amz-content-sha256:" + hash, "x-amz-date:" + stamp, ""}
	// Amazon wants this one signed if it is there. The names are in order.
	if t := req.Header.Get("Content-Type"); t != "" {
		signed, lines = "content-type;"+signed, append([]string{"content-type:" + t}, lines...)
	}
	canonical := strings.Join([]string{req.Method, req.URL.EscapedPath(), req.URL.RawQuery, strings.Join(lines, "\n"), signed, hash}, "\n")
	scope := day + "/" + c.region() + "/s3/aws4_request"
	sum = sha256.Sum256([]byte(canonical))
	key := []byte("AWS4" + c.Bucket.Key)
	for _, part := range []string{day, c.region(), "s3", "aws4_request"} {
		key = mac(key, part)
	}
	signature := hex.EncodeToString(mac(key, "AWS4-HMAC-SHA256\n"+stamp+"\n"+scope+"\n"+hex.EncodeToString(sum[:])))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.Bucket.KeyID+"/"+scope+", SignedHeaders="+signed+", Signature="+signature)
}

func mac(key []byte, text string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(text))
	return h.Sum(nil)
}
