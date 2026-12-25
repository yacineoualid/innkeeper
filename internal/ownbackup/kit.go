// SPDX-License-Identifier: AGPL-3.0-only

package ownbackup

import (
	"errors"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// Kit is what a restore takes from a recovery kit, a text file that package
// backups writes. What it does not say is empty.
type Kit struct {
	// Key is the recovery key.
	Key string
	// Repository is Innkeeper's own, as restic has it.
	Repository string
	// Region and AccessKeyID are a bucket's.
	Region, AccessKeyID string
}

// ParseKit reads a recovery kit. It may have been copied by hand, with other
// line ends and spaces, or have only its key.
func ParseKit(text string) Kit {
	var k Kit
	for l := range strings.Lines(text) {
		l = strings.TrimSpace(l)
		if k.Key == "" {
			if key, err := ParseKey(l); err == nil {
				k.Key = key
			}
		}
		if v, ok := strings.CutPrefix(l, "export AWS_ACCESS_KEY_ID="); ok {
			k.AccessKeyID = unquote(v)
		}
		if v, ok := strings.CutPrefix(l, "export AWS_DEFAULT_REGION="); ok {
			k.Region = unquote(v)
		}
		if v, ok := strings.CutPrefix(l, "restic -r "); ok {
			if at := strings.LastIndex(v, " restore "); at > 0 {
				k.Repository = unquote(strings.TrimSpace(v[:at]))
			}
		}
	}
	return k
}

// unquote takes the quotes off a word that was quoted for a shell.
func unquote(s string) string {
	if len(s) < 2 || s[0] != '\'' || s[len(s)-1] != '\'' {
		return s
	}
	return strings.ReplaceAll(s[1:len(s)-1], `'\''`, "'")
}

// Place is where a repository is: a directory, or a bucket.
type Place struct {
	Directory        string
	Endpoint, Bucket string
}

// InBucket reports whether it is a bucket.
func (p Place) InBucket() bool { return p.Bucket != "" }

// String names it for people.
func (p Place) String() string {
	if p.InBucket() {
		return "the bucket " + p.Bucket + " at " + p.Endpoint
	}
	return p.Directory
}

const (
	s3Scheme = "s3:"
	// s3Folder is where a bucket has what Innkeeper keeps.
	s3Folder = "innkeeper"
)

// ownFolder is Folder of an ID, at the end of an address, and projectFolder a
// project's.
var (
	ownFolder     = regexp.MustCompile(`^(.*)/control-plane/([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})$`)
	projectFolder = regexp.MustCompile(`^(.*)/projects/([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})$`)
)

var errNoAddress = errors.New("this is not where Innkeeper's own backup is: the recovery kit has the address under “Innkeeper's own backup”. It ends with control-plane/ and an ID")

// ParseAddress takes restic's name for Innkeeper's own repository apart.
func ParseAddress(address string) (p Place, id string, err error) {
	return parseAddress(address, ownFolder)
}

// ParseProjectAddress does so for a project's.
func ParseProjectAddress(address string) (p Place, id string, err error) {
	return parseAddress(address, projectFolder)
}

func parseAddress(address string, folder *regexp.Regexp) (p Place, id string, err error) {
	m := folder.FindStringSubmatch(strings.TrimRight(strings.TrimSpace(address), "/"))
	if m == nil {
		return p, "", errNoAddress
	}
	at, id := m[1], m[2]
	if s3, ok := strings.CutPrefix(at, s3Scheme); ok {
		u, err := url.Parse(s3)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return p, "", errNoAddress
		}
		bucket, rest, _ := strings.Cut(strings.Trim(u.Path, "/"), "/")
		if bucket == "" || rest != s3Folder {
			return p, "", errNoAddress
		}
		return Place{Endpoint: "https://" + u.Host, Bucket: bucket}, id, nil
	}
	if !path.IsAbs(at) || path.Clean(at) != at {
		return p, "", errNoAddress
	}
	return Place{Directory: at}, id, nil
}
