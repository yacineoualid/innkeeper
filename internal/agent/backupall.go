// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"archive/tar"
	"archive/zip"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// All of a project as one archive, for whoever takes it elsewhere (ADR-0052, decision 26). It is
// packed on the way, like every download from a backup, and nothing of it is written to the disk.
// People open it on any computer, so its names are ones that Windows takes, too, and each message
// of a mailbox is a file that mail programs open.

// allOf returns what writes all of a project's backup, with some texts in front.
func (r *restores) allOf(ctx context.Context, reader *backup.Reader, acct string, texts []*agentv1.TextFile) (func(context.Context, io.Writer) error, *agentv1.AgentResponse) {
	for _, t := range texts {
		if !filepath.IsLocal(t.GetName()) || path.Clean(t.GetName()) != t.GetName() {
			return nil, refusal(agentv1.AgentError_CODE_INVALID, fmt.Sprintf("%q is no name for a file in the archive", t.GetName()))
		}
	}
	// This also shows that the backup can be read, before anything is sent.
	facts, err := reader.Server(ctx)
	if err != nil {
		return nil, refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	return func(ctx context.Context, w io.Writer) error {
		a := &allArchive{Writer: zip.NewWriter(w), reader: reader}
		a.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
		for _, t := range texts {
			f, err := a.file(t.GetName(), 0o644, time.Now())
			if err != nil {
				return err
			}
			if _, err := io.WriteString(f, t.GetText()); err != nil {
				return err
			}
		}
		if err := r.addDatabases(ctx, a, acct); err != nil {
			return err
		}
		for _, id := range slices.Sorted(keysOf(facts.Mailboxes)) {
			if err := a.addMailbox(ctx, id, path.Join("mail", facts.Mailboxes[id])); err != nil {
				return fmt.Errorf("the mailbox %s: %w", facts.Mailboxes[id], err)
			}
		}
		asIs := func(name string) string { return name }
		if err := a.addFolder(ctx, backup.InVolumes, "volumes", asIs); err != nil {
			return fmt.Errorf("the volumes: %w", err)
		}
		if err := a.addFolder(ctx, backup.InFiles, "files", asIs); err != nil {
			return fmt.Errorf("the files: %w", err)
		}
		return a.Close()
	}, downloadAnswer(agentv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER, nil)
}

func keysOf(m map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// allArchive is the archive that is being written.
type allArchive struct {
	*zip.Writer
	reader *backup.Reader
}

func (a *allArchive) file(name string, mode fs.FileMode, at time.Time) (io.Writer, error) {
	h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: at}
	h.SetMode(mode)
	if mode.IsDir() {
		h.Name, h.Method = name+"/", zip.Store
	}
	return a.CreateHeader(h)
}

// addDatabases adds each database as SQL.
func (r *restores) addDatabases(ctx context.Context, a *allArchive, acct string) error {
	for _, engine := range []string{database.MariaDB, database.PostgreSQL} {
		files, err := databaseFiles(ctx, a.reader, engine, "")
		if err != nil {
			return err
		}
		var names []string
		for _, f := range files {
			name, _, _ := strings.Cut(f, ".")
			if database.CheckFullName(acct, name) == nil && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			continue
		}
		e := r.databases.engines[engine]
		if e == nil {
			return fmt.Errorf("this server does not run %s, which it takes to read the databases", engineName(engine))
		}
		as, err := r.host.DumpAs()
		if err != nil {
			return err
		}
		for _, name := range names {
			w, err := a.file(path.Join("databases", engine, name+".sql"), 0o644, time.Now())
			if err != nil {
				return err
			}
			if err := writeScript(ctx, a.reader, e, engine, name, as, w); err != nil {
				return err
			}
		}
	}
	return nil
}

// addFolder adds a folder of the backup, if it is there, under another name. rename returns the
// name of a file in it, or "" to leave it out.
func (a *allArchive) addFolder(ctx context.Context, from, to string, rename func(name string) string) error {
	there := false
	err := a.reader.List(ctx, from, false, func(n backup.Node) error {
		if n.Path != from {
			return nil
		}
		there = n.Type == backup.TypeFolder
		return errEnough
	})
	if err != nil && !errors.Is(err, errEnough) || !there {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	pr, pw := io.Pipe()
	defer func() { _ = pr.Close() }()
	go func() { _ = pw.CloseWithError(a.reader.CopyFolder(ctx, from, backup.Tar, pw)) }()
	for t := tar.NewReader(pr); ; {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			// What is left says whether all of it came.
			_, err := io.Copy(io.Discard, pr)
			return err
		}
		if err != nil {
			return err
		}
		name := path.Clean(h.Name)
		if name == "." {
			continue
		}
		if !filepath.IsLocal(name) {
			return fmt.Errorf("the backup has a file at %q", h.Name)
		}
		if name = rename(name); name == "" {
			continue
		}
		var body io.Reader
		mode := h.FileInfo().Mode()
		switch h.Typeflag {
		case tar.TypeDir:
		case tar.TypeReg:
			body = t
		case tar.TypeSymlink:
			body = strings.NewReader(h.Linkname) // as ZIP archives have them
		default:
			continue // a FIFO, a socket or a device, which nobody can take along
		}
		w, err := a.file(path.Join(to, name), mode, h.ModTime)
		if err != nil {
			return err
		}
		if body != nil {
			if _, err := io.Copy(w, body); err != nil {
				return err
			}
		}
	}
}

// addMailbox adds each message of a mailbox as a file, in folders with the names that people
// gave them, and the rules by which its owner has mail sorted.
func (a *allArchive) addMailbox(ctx context.Context, id, to string) error {
	return a.addFolder(ctx, path.Join(backup.InMail, id), to, func(name string) string {
		if name == mailserver.RulesIn {
			return "rules.sieve"
		}
		in, ok := strings.CutPrefix(name, "Maildir/")
		if !ok {
			return ""
		}
		m, ok := mailserver.ParseMessage(in)
		if !ok {
			return ""
		}
		return path.Join(plainPath(mailserver.FolderName(m.Folder)), plain(m.FileName()))
	})
}

// plainPath has the names of a path as every system takes them.
func plainPath(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		if parts[i] = plain(parts[i]); parts[i] == "" {
			parts[i] = "_"
		}
	}
	return path.Join(parts...)
}

// plain replaces what no name of a file may have on some system.
func plain(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	return strings.TrimRight(name, ". ")
}
