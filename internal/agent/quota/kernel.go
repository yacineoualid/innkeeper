// SPDX-License-Identifier: AGPL-3.0-only

package quota

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The kernel's calls for quotas by project, which are the same for ext4 and XFS.
const (
	quotaOn  = 0x800002 // Q_QUOTAON
	getQuota = 0x800007 // Q_GETQUOTA
	setQuota = 0x800008 // Q_SETQUOTA
	project  = 2        // PRJQUOTA
	format   = 4        // QFMT_VFS_V1

	getAttributes = 0x801c581f // FS_IOC_FSGETXATTR
	setAttributes = 0x401c5820 // FS_IOC_FSSETXATTR
	// inherit is the attribute of a folder that gives new files its mark:
	// FS_XFLAG_PROJINHERIT.
	inherit = 0x200
)

// Use is how much a project has on the disk, and how much the kernel lets it
// have; no limit is 0.
type Use struct {
	Bytes, Files           uint64
	BytesLimit, FilesLimit uint64
}

// dqblk is the kernel's struct if_dqblk.
type dqblk struct {
	// In units of 1 KiB, but for the space.
	bytesHard, bytesSoft, space uint64
	filesHard, filesSoft, files uint64
	bytesGrace, filesGrace      uint64
	valid/* of what is set */ uint32
	_/* as the kernel's has */ uint32
}

// limitsValid says that dqblk has limits: QIF_BLIMITS and QIF_ILIMITS.
const limitsValid = 1 | 4

func quotactl(command int, dev string, id uint32, arg unsafe.Pointer) unix.Errno {
	name, err := unix.BytePtrFromString(dev)
	if err != nil {
		return unix.EINVAL
	}
	_, _, no := unix.Syscall6(unix.SYS_QUOTACTL, uintptr(command<<8|project), uintptr(unsafe.Pointer(name)), uintptr(id), uintptr(arg), 0, 0) //nolint:gosec // the kernel only reads the name
	return no
}

// kernelUse returns how much a project uses.
func kernelUse(dev string, id uint32) (Use, error) {
	var b dqblk
	switch no := quotactl(getQuota, dev, id, unsafe.Pointer(&b)); no { //nolint:gosec // the kernel's struct
	case 0:
	case unix.ENOENT: // XFS knows nothing of it yet
		return Use{}, nil
	default:
		return Use{}, fmt.Errorf("ask the kernel how much project %d uses on %s: %w", id, dev, no)
	}
	return Use{Bytes: b.space, Files: b.files, BytesLimit: b.bytesHard << 10, FilesLimit: b.filesHard}, nil
}

// kernelLimit sets a project's limits; 0 is none.
func kernelLimit(dev string, id uint32, bytes, files uint64) error {
	b := dqblk{bytesHard: (bytes + 1023) >> 10, filesHard: files, valid: limitsValid}
	if no := quotactl(setQuota, dev, id, unsafe.Pointer(&b)); no != 0 { //nolint:gosec // the kernel's struct
		return fmt.Errorf("limit project %d on %s: %w", id, dev, no)
	}
	return nil
}

// attributes is the kernel's struct fsxattr.
type attributes struct {
	flags, extentSize, extents, project, cowExtentSize uint32
	_                                                  [8]byte
}

func ioctl(fd, request int, a *attributes) error {
	if _, _, no := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(request), uintptr(unsafe.Pointer(a))); no != 0 { //nolint:gosec // the kernel's struct
		return no
	}
	return nil
}

// marked says whether an open file counts for a project, and whether it is a
// folder that gives new files its mark.
func marked(fd int, id uint32) (bool, error) {
	var a attributes
	if err := ioctl(fd, getAttributes, &a); err != nil {
		return false, err
	}
	return a.project == id && a.flags&inherit != 0, nil
}

// kernelMark has an open file or folder count for a project. What is made in a
// folder from then on counts too.
func kernelMark(fd int, folder bool, id uint32) error {
	var a attributes
	if err := ioctl(fd, getAttributes, &a); err != nil {
		return err
	}
	want := a
	want.project = id
	if folder {
		want.flags |= inherit
	}
	if want == a {
		return nil
	}
	return ioctl(fd, setAttributes, &want)
}

// kernelMarked says whether a folder has its project's mark. One that is not
// there has none.
func kernelMarked(dir string, id uint32) (bool, error) {
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("open %s: %w", dir, err)
	}
	defer func() { _ = unix.Close(fd) }()
	ok, err := marked(fd, id)
	if err != nil {
		return false, fmt.Errorf("read the project of %s: %w", dir, err)
	}
	return ok, nil
}
