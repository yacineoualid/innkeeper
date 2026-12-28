// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/bucket"
)

// The backups of a removed project are deleted without restic: all that is in
// the repository's folder goes. Its keys go first, so that whoever finds the
// rest cannot read it any more.

// keysFolder is where a repository has its keys.
const keysFolder = "keys"

// DeleteRepository deletes a project's repository, for as long as it may take,
// and reports whether something is left.
func (h *Host) DeleteRepository(ctx context.Context, p Place, repository string, limit time.Duration) (more bool, err error) {
	if checkID(repository) != nil {
		return false, errors.New("the repository's ID is not valid")
	}
	if p.S3 == nil {
		return false, deleteDirectory(h.Root, p.Directory, folder(repository))
	}
	ctx, cancel := context.WithTimeout(ctx, limit+tryLimit)
	defer cancel()
	more, err = p.S3.delete(ctx, h.HTTP, h.Now, folder(repository), time.Now().Add(limit))
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("%s did not answer in time", p.S3.Endpoint)
	}
	return more, err
}

func deleteDirectory(root, dir, folder string) error {
	if err := checkDirectory(dir); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(root, dir, marker)); err != nil {
		return fmt.Errorf("%s is not as it was when it was tried: if it is on a disk of its own, that is not mounted", dir)
	}
	parent, err := openDirectory(root, filepath.Join(dir, filepath.Dir(folder)))
	if err != nil {
		return err
	}
	at := filepath.Join(parent, filepath.Base(folder))
	switch fi, err := os.Lstat(at); {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case !fi.IsDir():
		return fmt.Errorf("%s is not a directory", at)
	}
	return errors.Join(os.RemoveAll(filepath.Join(at, keysFolder)), os.RemoveAll(at))
}

// objectForm is how the names of a repository's files are; empty for the folder
// itself, which some programs make.
var objectForm = regexp.MustCompile(`^[A-Za-z0-9/_-]*$`)

// deleters is how many files are deleted at once.
const deleters = 8

// delete deletes all files in a folder until a time, and reports whether some
// are left.
func (s *S3) delete(ctx context.Context, client *http.Client, now func() time.Time, folder string, until time.Time) (more bool, err error) {
	if err := s.check(); err != nil {
		return false, err
	}
	c := s.client(client, now)
	for _, in := range []string{s3Folder + folder + "/" + keysFolder + "/", s3Folder + folder + "/"} {
		for {
			names, err := ownFiles(ctx, c, in)
			if err != nil {
				return false, fmt.Errorf("the files there cannot be listed: %w", err)
			}
			if len(names) == 0 {
				break
			}
			if left, err := deleteAll(ctx, c, names, until); err != nil || left {
				return left, err
			}
		}
	}
	return false, nil
}

// ownFiles returns the first files whose names begin with a prefix.
func ownFiles(ctx context.Context, c *bucket.Client, prefix string) ([]string, error) {
	names, err := c.List(ctx, prefix, 1000)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		// What it names goes: only what was asked for may.
		if rest, ok := strings.CutPrefix(name, prefix); !ok || !objectForm.MatchString(rest) {
			return nil, errors.New("it has files there that are not of the backups")
		}
	}
	return names, nil
}

// deleteAll deletes some files, several at once, and reports whether time ran
// out before the last.
func deleteAll(ctx context.Context, c *bucket.Client, names []string, until time.Time) (left bool, err error) {
	next := make(chan string)
	failed := make(chan error, deleters)
	var wg sync.WaitGroup
	for range deleters {
		one := *c // it may learn the region
		wg.Go(func() {
			for name := range next {
				if err := one.Delete(ctx, name); err != nil {
					failed <- err
					return
				}
			}
		})
	}
	for _, name := range names {
		if left = time.Now().After(until); left {
			break
		}
		select {
		case next <- name:
			continue
		case err = <-failed:
		}
		break
	}
	close(next)
	wg.Wait()
	close(failed)
	for e := range failed {
		if err == nil {
			err = e
		}
	}
	if err != nil {
		return false, fmt.Errorf("a file cannot be deleted there: %w", err)
	}
	return left, nil
}
