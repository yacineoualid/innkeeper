// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/bucket"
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

// client asks for the bucket.
func (s *S3) client(h *http.Client, now func() time.Time) *bucket.Client {
	return &bucket.Client{Bucket: bucket.Bucket{Endpoint: s.Endpoint, Region: s.Region, Name: s.Bucket, KeyID: s.KeyID, Key: s.Key}, HTTP: h, Now: now, Agent: "innkeeper-agent"}
}

func (s *S3) check() error { return s.client(nil, nil).Bucket.Check() }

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
	c := s.client(client, now)
	want, name := make([]byte, 64), make([]byte, 8)
	_, _ = rand.Read(want) // never fails (crypto/rand)
	_, _ = rand.Read(name)
	key := s3Folder + ".try-" + hex.EncodeToString(name)
	if err := c.Put(ctx, key, want, "", ""); err != nil {
		return nil, fmt.Errorf("a file cannot be written there: %w", err)
	}
	got, readErr := c.Get(ctx, key, "")
	// restic takes its own lock away after each backup.
	if err := c.Delete(ctx, key); err != nil {
		return nil, fmt.Errorf("a file cannot be deleted there: %w", err)
	}
	if readErr != nil {
		return nil, fmt.Errorf("a file that was written there cannot be read back: %w", readErr)
	}
	if !bytes.Equal(got, want) {
		return nil, errors.New("a file that was written there came back changed")
	}
	// Not every key may ask, and not every storage knows the question.
	b, err := c.Get(ctx, "", "versioning=")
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
