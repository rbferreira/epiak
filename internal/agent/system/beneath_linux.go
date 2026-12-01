// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package system

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// beneath opens files below one directory (/etc) and never leaves it: no ".." and no symbolic link
// anywhere on the way, checked by the kernel at the open itself, not by looking at the path first.
// A directory swapped for a link between a check and an open cannot be followed.
type beneath struct{ fd int }

// openBeneath opens dir (following its own link, once) as the base of every later open.
func openBeneath(dir string) (*beneath, error) {
	fd, err := unix.Open(dir, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return &beneath{fd}, nil
}

func (b *beneath) Close() { _ = unix.Close(b.fd) }

// useOpenat2 is false in a test that wants the walk of components.
var useOpenat2 = true

var errNotRegular = errors.New("not a regular file")

// open opens rel, a clean relative path with no "..", with flags. openat2 does it in one call
// (RESOLVE_BENEATH, RESOLVE_NO_SYMLINKS) on a kernel from 5.6; on an older one, or where a sandbox
// refuses the call, the components are walked with openat and O_NOFOLLOW, which refuses a link in
// every one of them.
func (b *beneath) open(rel string, flags int) (int, error) {
	if rel == "" {
		rel = "."
	}
	comps := strings.Split(rel, "/")
	for _, c := range comps {
		if c == "" || c == ".." {
			return -1, fmt.Errorf("system: %q is not below the base", rel)
		}
	}
	how := &unix.OpenHow{Flags: uint64(flags | unix.O_CLOEXEC),
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS}
	for useOpenat2 {
		fd, err := unix.Openat2(b.fd, rel, how)
		if err == nil {
			return fd, nil
		}
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EPERM) {
			return -1, err
		}
		break
	}
	dir := b.fd
	for i, c := range comps {
		last := i == len(comps)-1
		fl := unix.O_PATH | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
		if last {
			fl = flags | unix.O_NOFOLLOW | unix.O_CLOEXEC
		}
		fd, err := unix.Openat(dir, c, fl, 0)
		if dir != b.fd {
			_ = unix.Close(dir)
		}
		if err != nil {
			return -1, err
		}
		dir = fd
	}
	return dir, nil
}

// openFile opens a regular file for reading. The file is looked at (fstat) through a descriptor
// that cannot read or do anything (O_PATH) before it is opened for real: opening a device can act,
// and a FIFO would wait. A file that is not regular is errNotRegular.
func (b *beneath) openFile(rel string) (*os.File, error) {
	pfd, err := b.open(rel, unix.O_PATH)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(pfd) }()
	var st unix.Stat_t
	if err := unix.Fstat(pfd, &st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, errNotRegular
	}
	fd, err := unix.Open(fmt.Sprintf("/proc/self/fd/%d", pfd), unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), rel), nil
}

// openDir opens a directory for listing; "" is the base itself.
func (b *beneath) openDir(rel string) (*os.File, error) {
	fd, err := b.open(rel, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), rel), nil
}
