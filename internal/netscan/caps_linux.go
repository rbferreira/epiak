// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package netscan

import (
	"sync"
	"syscall"
	"unsafe"
)

// capNetRaw is CAP_NET_RAW: the right to open raw sockets, ping's fallback when unprivileged ICMP
// sockets are not allowed (spec 029: the container image).
const capNetRaw = 13

var raiseOnce sync.Once

// raiseNetRaw makes CAP_NET_RAW effective when the process holds it as permitted only. The
// container image gives the binary the capability as permitted, not effective: a file with an
// effective capability that the runtime dropped would not even start, while a permitted one
// starts everywhere and is used only when the runtime grants it. Capabilities belong to each
// thread, so the change is applied to all of them. Anything failing leaves things as they were.
func raiseNetRaw() {
	raiseOnce.Do(func() {
		hdr := struct {
			version uint32
			pid     int32
		}{version: 0x20080522} // _LINUX_CAPABILITY_VERSION_3
		var data [2]struct{ effective, permitted, inheritable uint32 }
		if _, _, e := syscall.RawSyscall(syscall.SYS_CAPGET, uintptr(unsafe.Pointer(&hdr)), uintptr(unsafe.Pointer(&data[0])), 0); e != 0 {
			return
		}
		const bit = 1 << capNetRaw
		if data[0].permitted&bit == 0 || data[0].effective&bit != 0 {
			return
		}
		data[0].effective |= bit
		// AllThreadsSyscall needs a build without cgo, as releases are (ADR-0002); with cgo it
		// declines and ping keeps its own message.
		_, _, _ = syscall.AllThreadsSyscall(syscall.SYS_CAPSET, uintptr(unsafe.Pointer(&hdr)), uintptr(unsafe.Pointer(&data[0])), 0)
	})
}
