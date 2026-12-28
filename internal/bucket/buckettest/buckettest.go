// SPDX-License-Identifier: AGPL-3.0-only

// Package buckettest is a small S3-compatible storage for tests. It believes every signature.
package buckettest

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// File is one in the bucket.
type File struct {
	Body, Type, Cache string
	At                time.Time
}

// Storage has one bucket, at /<name>/.
type Storage struct {
	Name string
	// NoTypes has it forget what a file is, as some storages do.
	NoTypes bool

	mu     sync.Mutex
	files  map[string]File
	public bool
	odd    func(w http.ResponseWriter, r *http.Request, stranger bool) bool
	agent  string
	log    []string
}

// Public says whether everybody may read the bucket.
func (s *Storage) Public(yes bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.public = yes
}

// Odd has something else answer, if it says yes. Nil ends that.
func (s *Storage) Odd(f func(w http.ResponseWriter, r *http.Request, stranger bool) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.odd = f
}

// File returns one, or nothing.
func (s *Storage) File(name string) File {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files[name]
}

// Set puts one there, or takes it away if it is nothing.
func (s *Storage) Set(name string, f File) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set(name, f)
}

func (s *Storage) set(name string, f File) {
	if s.files == nil {
		s.files = map[string]File{}
	}
	if s.files[name] = f; f == (File{}) {
		delete(s.files, name)
	}
}

// Agent is what the last one who had a key called itself.
func (s *Storage) Agent() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.agent
}

// Asked returns what was asked for since the last call, such as "PUT index.html", with "stranger" before
// what came without a key.
func (s *Storage) Asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.log
	s.log = nil
	return out
}

// Refuse answers as the storages do.
func Refuse(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "<?xml version=\"1.0\"?><Error><Code>%s</Code><Message>no</Message></Error>", code)
}

// ServeHTTP implements http.Handler.
func (s *Storage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name, ok := strings.CutPrefix(r.URL.Path, "/"+s.Name+"/")
	stranger, did := r.Header.Get("Authorization") == "", r.Method+" "+name
	if stranger {
		did = "stranger " + did
	} else {
		s.agent = r.Header.Get("User-Agent")
	}
	s.log = append(s.log, did)
	if s.odd != nil && s.odd(w, r, stranger) {
		return
	}
	f, there := s.files[name]
	switch q := r.URL.Query(); {
	case !ok:
		Refuse(w, http.StatusNotFound, "NoSuchBucket")
	case stranger && (!s.public || r.Method != http.MethodGet || name == ""):
		Refuse(w, http.StatusForbidden, "AccessDenied")
	case q.Get("list-type") == "2":
		most, _ := strconv.Atoi(q.Get("max-keys"))
		_, _ = io.WriteString(w, `<?xml version="1.0"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
		for _, n := range slices.Sorted(maps.Keys(s.files)) {
			if strings.HasPrefix(n, q.Get("prefix")) && most > 0 {
				most--
				_, _ = fmt.Fprintf(w, "<Contents><Key>%s</Key><Size>1</Size></Contents>", n)
			}
		}
		_, _ = io.WriteString(w, "</ListBucketResult>")
	case r.Method == http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		s.set(name, File{Body: string(body), Type: r.Header.Get("Content-Type"), Cache: r.Header.Get("Cache-Control"), At: time.Now()})
	case r.Method == http.MethodDelete:
		s.set(name, File{})
		w.WriteHeader(http.StatusNoContent)
	case !there:
		Refuse(w, http.StatusNotFound, "NoSuchKey")
	default:
		if s.NoTypes {
			f.Type = "application/octet-stream"
		}
		w.Header().Set("Content-Type", f.Type)
		w.Header().Set("Cache-Control", f.Cache)
		w.Header().Set("Last-Modified", f.At.UTC().Format(http.TimeFormat))
		_, _ = io.WriteString(w, f.Body)
	}
}
