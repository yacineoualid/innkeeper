// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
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

// S3 is a bucket of S3-compatible storage.
type S3 struct {
	// Endpoint is an https URL, without a path.
	Endpoint string
	// Region is empty to have the storage name it.
	Region, Bucket, KeyID, Key string
}

// s3Folder is where a bucket has what Innkeeper keeps.
const s3Folder = "innkeeper/"

var (
	bucketForm = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	regionForm = regexp.MustCompile(`^[a-z0-9-]{0,64}$`)
	// keyForm leaves out what could end the value in the credentials file.
	keyForm = regexp.MustCompile(`^[A-Za-z0-9/+=._~:@-]{1,512}$`)
)

func (s *S3) check() error {
	u, err := url.Parse(s.Endpoint)
	switch {
	case err != nil || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "":
		return errors.New("the endpoint must be an address such as https://s3.eu-central-1.amazonaws.com, without a path")
	case u.Scheme != "https":
		return errors.New("the endpoint must start with https://, so that nobody on the way sees the key")
	case !bucketForm.MatchString(s.Bucket):
		return errors.New("the bucket's name is not valid")
	case !regionForm.MatchString(s.Region):
		return errors.New("the region is not valid")
	case !keyForm.MatchString(s.KeyID) || !keyForm.MatchString(s.Key):
		return errors.New("the access key has characters that no storage gives out: copy it again")
	}
	return nil
}

// repository is restic's name for a project's repository in the bucket.
func (s *S3) repository(folder string) string {
	return "s3:" + strings.TrimSuffix(s.Endpoint, "/") + "/" + s.Bucket + "/" + s3Folder + folder
}

// credentials is the file that restic reads the key from.
func (s *S3) credentials() string {
	return "[default]\naws_access_key_id = " + s.KeyID + "\naws_secret_access_key = " + s.Key + "\n"
}

// try writes, reads and deletes a small object. It reports whether the bucket
// keeps what is deleted, or nil if the storage does not say.
func (s *S3) try(ctx context.Context, client *http.Client, now func() time.Time) (*bool, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	c := &s3Client{s: *s, http: client, now: now}
	want, name := make([]byte, 64), make([]byte, 8)
	_, _ = rand.Read(want) // never fails (crypto/rand)
	_, _ = rand.Read(name)
	key := s3Folder + ".try-" + hex.EncodeToString(name)
	if _, err := c.do(ctx, http.MethodPut, key, "", want); err != nil {
		return nil, fmt.Errorf("a file cannot be written there: %w", err)
	}
	got, readErr := c.do(ctx, http.MethodGet, key, "", nil)
	// restic takes its own lock away after each backup.
	if _, err := c.do(ctx, http.MethodDelete, key, "", nil); err != nil {
		return nil, fmt.Errorf("a file cannot be deleted there: %w", err)
	}
	if readErr != nil {
		return nil, fmt.Errorf("a file that was written there cannot be read back: %w", readErr)
	}
	if !bytes.Equal(got, want) {
		return nil, errors.New("a file that was written there came back changed")
	}
	// Not every key may ask, and not every storage knows the question.
	b, err := c.do(ctx, http.MethodGet, "", "versioning=", nil)
	if err != nil {
		return nil, nil //nolint:nilerr,nilnil // it does not say
	}
	var v struct {
		XMLName xml.Name `xml:"VersioningConfiguration"`
		Status  string   `xml:"Status"`
	}
	if xml.Unmarshal(b, &v) != nil {
		return nil, nil //nolint:nilerr,nilnil // it does not say
	}
	kept := v.Status == "Enabled"
	return &kept, nil
}

// s3Client sends the few requests that try and delete need, signed with AWS's Signature
// Version 4. restic has a client of its own.
type s3Client struct {
	s    S3
	http *http.Client
	now  func() time.Time
}

// s3Error is what the storage answers when it refuses.
type s3Error struct {
	Status  int    `xml:"-"`
	Code    string `xml:"Code"`
	Message string `xml:"Message"`
	Region  string `xml:"Region"`
}

func (e *s3Error) Error() string {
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

func (c *s3Client) do(ctx context.Context, method, key, query string, body []byte) ([]byte, error) {
	b, err := c.once(ctx, method, key, query, body)
	// Without a region, or with a wrong one, the storage says which it is.
	var refused *s3Error
	if errors.As(err, &refused) && refused.Region != "" && refused.Region != c.region() && regionForm.MatchString(refused.Region) {
		if c.s.Region != "" {
			return nil, fmt.Errorf("the bucket is in the region %s", refused.Region)
		}
		c.s.Region = refused.Region
		return c.once(ctx, method, key, query, body)
	}
	return b, err
}

func (c *s3Client) region() string {
	if c.s.Region != "" {
		return c.s.Region
	}
	return "us-east-1"
}

// maxAnswer is more than any answer has: a list of 1,000 files is the longest.
const maxAnswer = 4 << 20

func (c *s3Client) once(ctx context.Context, method, key, query string, body []byte) ([]byte, error) {
	u, err := url.Parse(c.s.Endpoint)
	if err != nil {
		return nil, err
	}
	// Amazon wants the bucket in the host's name; the others take it in the
	// path, as restic does.
	u.Path = "/" + c.s.Bucket + "/" + key
	if strings.HasSuffix(u.Hostname(), ".amazonaws.com") {
		u.Host, u.Path = c.s.Bucket+"."+u.Host, "/"+key
	}
	u.RawQuery = query
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	c.sign(req, body)
	resp, err := c.http.Do(req)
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
		refused := &s3Error{Status: resp.StatusCode}
		_ = xml.Unmarshal(got, refused)
		return nil, refused
	}
	return got, nil
}

// sign adds the headers of Signature Version 4. The keys used here need no
// escaping, and the queries are escaped and in order.
func (c *s3Client) sign(req *http.Request, body []byte) {
	at := c.now().UTC()
	stamp, day := at.Format("20060102T150405Z"), at.Format("20060102")
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", hash)
	req.Header.Set("User-Agent", "innkeeper-agent")
	const signed = "host;x-amz-content-sha256;x-amz-date"
	canonical := strings.Join([]string{
		req.Method, req.URL.EscapedPath(), req.URL.RawQuery,
		"host:" + req.URL.Host, "x-amz-content-sha256:" + hash, "x-amz-date:" + stamp, "",
		signed, hash,
	}, "\n")
	scope := day + "/" + c.region() + "/s3/aws4_request"
	sum = sha256.Sum256([]byte(canonical))
	key := []byte("AWS4" + c.s.Key)
	for _, part := range []string{day, c.region(), "s3", "aws4_request"} {
		key = mac(key, part)
	}
	signature := hex.EncodeToString(mac(key, "AWS4-HMAC-SHA256\n"+stamp+"\n"+scope+"\n"+hex.EncodeToString(sum[:])))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.s.KeyID+"/"+scope+", SignedHeaders="+signed+", Signature="+signature)
}

func mac(key []byte, text string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(text))
	return h.Sum(nil)
}
