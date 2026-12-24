// SPDX-License-Identifier: AGPL-3.0-only

package webstack

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// siteType is SELinux's type of the files of PHP sites.
const siteType = "httpd_user_content_t"

// maxLabelDepth is how many folders may be in each other: one is open for each.
const maxLabelDepth = 256

// LabelPrepared gives a folder in an open one the labels that it needs as the
// document root of a PHP site, on a server with SELinux. Then Apache can read
// it as soon as it takes that place. It follows no links: the folder is in a
// project's home.
func (s *Stack) LabelPrepared(dir int, name string) error {
	if !s.selinux() {
		return nil
	}
	return labelTree(dir, name, siteType, 0)
}

func labelTree(dir int, name, typ string, depth int) error {
	// The file itself, whatever it is by now, and nothing that it leads to.
	fd, err := unix.Openat(dir, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", name, err)
	}
	defer func() { _ = unix.Close(fd) }()
	label := []byte("system_u:object_r:" + typ + ":s0\x00")
	if err := unix.Setxattr("/proc/self/fd/"+strconv.Itoa(fd), "security.selinux", label, 0); err != nil {
		return fmt.Errorf("label %s: %w", name, err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return nil
	}
	if depth == maxLabelDepth {
		return errors.New("there are too many folders in each other")
	}
	list, err := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", name, err)
	}
	f := os.NewFile(uintptr(list), name) //nolint:gosec // a descriptor
	defer func() { _ = f.Close() }()
	for {
		names, err := f.Readdirnames(512)
		for _, n := range names {
			if err := labelTree(list, n, typ, depth+1); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
	}
}
