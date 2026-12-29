// SPDX-License-Identifier: AGPL-3.0-only

package ftpd

import (
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	ftpserver "github.com/fclairamb/ftpserverlib"
	"github.com/pkg/sftp"
	"github.com/spf13/afero"

	"github.com/yacineoualid/innkeeper/internal/hosting/ftp"
)

var (
	errReadOnly = errors.New("this login may only read")
	errName     = errors.New("the name has characters that cannot be written here")
	errNotHere  = errors.New("this is not possible here")
)

// files are those of a login: the folder that its cage shows, which is "/" for it. What it
// may do there, the kernel decides.
type files struct {
	c        *sftp.Client
	base     string
	readOnly bool
	log      *slog.Logger

	mu sync.Mutex
	on *transfer
}

// The ways in which the library asks for files. It makes no links with this.
var (
	_ afero.Fs                                    = (*files)(nil)
	_ ftpserver.ClientDriverExtensionFileList     = (*files)(nil)
	_ ftpserver.ClientDriverExtentionFileTransfer = (*files)(nil)
	_ ftpserver.ClientDriverExtensionRemoveDir    = (*files)(nil)
	_ ftpserver.ClientDriverExtensionSite         = (*files)(nil)
)

// strange reports whether a name has something that could look like the end of a line, or
// change what a terminal shows.
func strange(name string) bool {
	return strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f || r >= 0x80 && r < 0xa0 || r == 0x2028 || r == 0x2029 })
}

// at is where a file is for the sftp-server.
func (f *files) at(name string) (string, error) {
	if strange(name) {
		return "", errName
	}
	return path.Join(f.base, path.Clean("/"+name)), nil
}

// change is at for what somebody wants to change.
func (f *files) change(name string) (string, error) {
	if f.readOnly {
		return "", errReadOnly
	}
	p, err := f.at(name)
	if err == nil && p == f.base {
		return "", errNotHere
	}
	return p, err
}

// info is a file as FTP programs know them: a folder or a file, with the rights that chmod
// takes. Others make lines that they do not understand.
type info struct {
	fs.FileInfo
	name string
	mode fs.FileMode
	size int64
}

func (i info) Name() string      { return i.name }
func (i info) Mode() fs.FileMode { return i.mode }
func (i info) IsDir() bool       { return i.mode.IsDir() }
func (i info) Size() int64       { return i.size }
func (i info) Sys() any          { return nil }

func plain(name string, fi fs.FileInfo) info {
	return info{fi, name, fi.Mode() & (fs.ModeDir | fs.ModePerm), fi.Size()}
}

func (f *files) Stat(name string) (os.FileInfo, error) {
	p, err := f.at(name)
	if err != nil {
		return nil, err
	}
	fi, err := f.c.Stat(p)
	if err != nil {
		return nil, tell(err)
	}
	return plain(path.Base(path.Clean("/"+name)), fi), nil
}

func (f *files) ReadDir(name string) ([]os.FileInfo, error) {
	p, err := f.at(name)
	if err != nil {
		return nil, err
	}
	list, err := f.c.ReadDir(p)
	if err != nil {
		return nil, tell(err)
	}
	out := make([]os.FileInfo, 0, len(list))
	for _, fi := range list {
		if strange(fi.Name()) {
			continue
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			// What it leads to, or an empty file that one can at least delete.
			to, err := f.c.Stat(path.Join(p, fi.Name()))
			if err != nil {
				out = append(out, info{fi, fi.Name(), 0o777, 0})
				continue
			}
			fi = info{to, fi.Name(), to.Mode(), to.Size()}
		}
		out = append(out, plain(fi.Name(), fi))
	}
	return out, nil
}

func (f *files) Mkdir(name string, _ os.FileMode) error {
	p, err := f.change(name)
	if err != nil {
		return err
	}
	return f.did("folder made", name, f.c.Mkdir(p))
}

// Remove removes a file, or a link to a folder.
func (f *files) Remove(name string) error {
	p, err := f.change(name)
	if err != nil {
		return err
	}
	fi, err := f.c.Lstat(p)
	if err != nil {
		return tell(err)
	}
	if fi.IsDir() {
		return errors.New("this is a folder")
	}
	return f.did("deleted", name, f.c.Remove(p))
}

// RemoveDir implements ftpserver.ClientDriverExtensionRemoveDir.
func (f *files) RemoveDir(name string) error {
	p, err := f.change(name)
	if err != nil {
		return err
	}
	return f.did("folder deleted", name, f.c.RemoveDirectory(p))
}

func (f *files) Rename(from, to string) error {
	a, err := f.change(from)
	if err != nil {
		return err
	}
	b, err := f.change(to)
	if err != nil {
		return err
	}
	err = f.c.PosixRename(a, b)
	if err == nil {
		f.log.Info("renamed", "file", from, "to", to)
	}
	return tell(err)
}

func (f *files) Chmod(name string, mode os.FileMode) error {
	p, err := f.change(name)
	if err != nil {
		return err
	}
	fi, err := f.c.Stat(p)
	if err != nil {
		return tell(err)
	}
	// A folder's group goes on to what is made in it, as the web servers need it.
	return tell(f.c.Chmod(p, mode&fs.ModePerm|fi.Mode()&fs.ModeSetgid))
}

func (f *files) Chtimes(name string, atime, mtime time.Time) error {
	p, err := f.change(name)
	if err != nil {
		return err
	}
	return tell(f.c.Chtimes(p, atime, mtime))
}

// did writes a change down.
func (f *files) did(what, name string, err error) error {
	if err == nil {
		f.log.Info(what, "file", name)
	}
	return tell(err)
}

// Site implements ftpserver.ClientDriverExtensionSite: of all that programs can want of a
// single server, there is chmod.
func (f *files) Site(param string) *ftpserver.AnswerCommand {
	if what, _, _ := strings.Cut(param, " "); strings.EqualFold(what, "CHMOD") {
		return nil
	}
	return &ftpserver.AnswerCommand{Code: ftpserver.StatusCommandNotImplemented, Message: "There is only SITE CHMOD here"}
}

// transfer is a file on its way.
type transfer struct {
	file *sftp.File
	f    *files
	what string
	name string

	mu    sync.Mutex
	bytes uint64
	broke bool
}

// GetHandle opens a file, to be read or written.
func (f *files) GetHandle(name string, flags int, offset int64) (ftpserver.FileTransfer, error) {
	what, where := ftp.Downloads, f.at
	if flags&(os.O_WRONLY|os.O_RDWR) != 0 {
		what, where = ftp.Uploads, f.change
	}
	p, err := where(name)
	if err != nil {
		return nil, err
	}
	if fi, err := f.c.Stat(p); err == nil && !fi.Mode().IsRegular() {
		return nil, errors.New("this is not a file")
	}
	file, err := f.c.OpenFile(p, flags)
	if err != nil {
		return nil, tell(err)
	}
	from, whence := offset, io.SeekStart
	if flags&os.O_APPEND != 0 {
		from, whence = 0, io.SeekEnd
	}
	if from > 0 || whence == io.SeekEnd {
		if _, err := file.Seek(from, whence); err != nil {
			return nil, errors.Join(tell(err), file.Close())
		}
	}
	t := &transfer{file: file, f: f, what: what, name: name}
	f.mu.Lock()
	f.on = t
	f.mu.Unlock()
	return t, nil
}

// It reads and writes one piece after the other. The sftp package can do many at once,
// but an upload that breaks off would leave holes, and could not go on where it was.

func (t *transfer) Read(b []byte) (int, error)  { return t.count(t.file.Read(b)) }
func (t *transfer) Write(b []byte) (int, error) { return t.count(t.file.Write(b)) }

func (t *transfer) count(n int, err error) (int, error) {
	t.mu.Lock()
	t.bytes += uint64(max(n, 0)) //nolint:gosec // not negative
	t.mu.Unlock()
	if err != nil && !errors.Is(err, io.EOF) {
		err = tell(err)
	}
	return n, err
}

func (t *transfer) Seek(offset int64, whence int) (int64, error) { return t.file.Seek(offset, whence) }

// TransferError implements ftpserver.FileTransferError.
func (t *transfer) TransferError(error) {
	t.mu.Lock()
	t.broke = true
	t.mu.Unlock()
}

func (t *transfer) Close() error {
	t.f.mu.Lock()
	if t.f.on == t {
		t.f.on = nil
	}
	t.f.mu.Unlock()
	err := t.file.Close()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.what == ftp.Uploads {
		t.f.log.Info("uploaded", "file", t.name, "bytes", t.bytes, "whole", err == nil && !t.broke)
	}
	return tell(err)
}

// doing is what goes on right now.
func (f *files) doing() ftp.News {
	f.mu.Lock()
	t := f.on
	f.mu.Unlock()
	if t == nil {
		return ftp.News{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return ftp.News{Doing: t.what, File: t.name, Bytes: t.bytes}
}

// tell says what went wrong in few words. The sftp-server's own have paths of the server.
func tell(err error) error {
	var status *sftp.StatusError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("there is no such file or folder")
	case errors.Is(err, fs.ErrPermission):
		return errors.New("the permissions do not allow it")
	case errors.Is(err, fs.ErrExist):
		return errors.New("it is there already")
	case errors.As(err, &status):
		return errors.New("it did not work: the disk space may be used up, the folder may not be empty, or the name is taken")
	}
	return errors.New("the connection to the files is lost: sign in again")
}

// What the library never needs, as it has better ways above.

func (f *files) Name() string                                          { return "files" }
func (f *files) Create(string) (afero.File, error)                     { return nil, errNotHere }
func (f *files) Open(string) (afero.File, error)                       { return nil, errNotHere }
func (f *files) MkdirAll(string, os.FileMode) error                    { return errNotHere }
func (f *files) RemoveAll(string) error                                { return errNotHere }
func (f *files) Chown(string, int, int) error                          { return errNotHere }
func (f *files) OpenFile(string, int, os.FileMode) (afero.File, error) { return nil, errNotHere }
