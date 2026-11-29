// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package localfiles

import (
	"context"
	"errors"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Reread is the safety net under inotify: the directory is read again this often regardless
// (research R17), which also catches changes to the directories above it.
const Reread = 5 * time.Minute

// settle collects the burst of events an editor or a package manager makes into one reload.
const settle = 500 * time.Millisecond

// Watch calls changed when a file of dir may have changed, and every reread, until ctx ends.
func Watch(ctx context.Context, dir string, reread time.Duration, changed func()) {
	events := make(chan struct{}, 1)
	go watchDir(ctx, dir, events)
	t := time.NewTicker(reread)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			changed()
		case <-events:
			select {
			case <-ctx.Done():
				return
			case <-time.After(settle):
			}
			// Drop what arrived while settling: this reload covers it.
			select {
			case <-events:
			default:
			}
			changed()
		}
	}
}

// watchDir signals events on dir until ctx ends. When the directory cannot be watched (it does
// not exist yet), it tries again every reread; the periodic read covers the meantime.
func watchDir(ctx context.Context, dir string, events chan<- struct{}) {
	for ctx.Err() == nil {
		fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
		if err == nil {
			_, err = unix.InotifyAddWatch(fd, dir, unix.IN_CREATE|unix.IN_DELETE|unix.IN_MODIFY|unix.IN_MOVED_TO|
				unix.IN_MOVED_FROM|unix.IN_ATTRIB|unix.IN_CLOSE_WRITE|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF)
			if err == nil {
				readEvents(ctx, fd, events)
			}
			_ = unix.Close(fd)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(Reread):
		}
	}
}

// readEvents signals each batch of events until ctx ends or the directory goes. It polls with a
// timeout, since closing an inotify descriptor does not wake a read blocked on it.
func readEvents(ctx context.Context, fd int, events chan<- struct{}) {
	buf := make([]byte, 64*(unix.SizeofInotifyEvent+unix.NAME_MAX+1))
	for ctx.Err() == nil {
		ready, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 1000)
		if errors.Is(err, unix.EINTR) || ready == 0 {
			continue
		}
		if err != nil {
			return
		}
		n, err := unix.Read(fd, buf)
		if errors.Is(err, unix.EAGAIN) {
			continue
		}
		if err != nil || n <= 0 {
			return
		}
		select {
		case events <- struct{}{}:
		default:
		}
		for off := 0; off+unix.SizeofInotifyEvent <= n; {
			ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
			if ev.Mask&(unix.IN_DELETE_SELF|unix.IN_MOVE_SELF|unix.IN_IGNORED) != 0 {
				return // the directory itself went: watch it again when it is back
			}
			off += unix.SizeofInotifyEvent + int(ev.Len)
		}
	}
}
