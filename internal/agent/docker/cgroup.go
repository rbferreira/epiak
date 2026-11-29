// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package docker

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// A container's usage comes from its cgroup v2 files, found through its main process
// (/proc/<pid>/cgroup), never from the engine's stats call (spec 081, FR-006): one call per
// container per round is the cost that grows with the containers, the files cost nothing to root.

// maxFile caps every file read here.
const maxFile = 64 << 10

// usage is what a running container's cgroup says. A field whose file is absent stays unknown
// (its has* is false), never zero.
type usage struct {
	cpuUser, cpuSystem float64 // seconds
	cpuLimit           float64 // CPUs; 0 means no limit
	workingSet         float64
	memLimit           float64 // 0 means no limit
	swap               float64
	pids               float64
	oomKills           float64
	hasCPU, hasMem     bool
	hasSwap, hasPids   bool
	hasOOM             bool
}

// cgroupV2 reports whether root is a cgroup v2 (unified) hierarchy. On cgroup v1, or a hybrid
// layout, usage is unknown (FR-007).
func cgroupV2(root string) bool {
	_, err := os.Stat(filepath.Join(root, "cgroup.controllers"))
	return err == nil
}

// cgroupDir is the cgroup directory of process pid, under root: the "0::" line of its
// /proc/<pid>/cgroup, which names it relative to the reader's cgroup namespace, so it is right for
// Docker's systemd and cgroupfs drivers, Podman's libpod scopes and inside an LXC alike.
func cgroupDir(proc, root string, pid int) (string, error) {
	if pid <= 0 {
		return "", errors.New("docker: no process")
	}
	b, err := readSmall(filepath.Join(proc, strconv.Itoa(pid), "cgroup"))
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		if rel, ok := strings.CutPrefix(line, "0::"); ok {
			dir := filepath.Join(root, filepath.Clean("/"+strings.TrimSpace(rel)))
			if dir != root && !strings.HasPrefix(dir, root+string(filepath.Separator)) {
				return "", fmt.Errorf("docker: cgroup %q outside %s", rel, root)
			}
			return dir, nil
		}
	}
	return "", errors.New("docker: no cgroup v2 line")
}

// readUsage reads a container's cgroup directory.
func readUsage(dir string) usage {
	var u usage
	if kv, err := keyValues(filepath.Join(dir, "cpu.stat")); err == nil {
		user, okU := kv["user_usec"]
		system, okS := kv["system_usec"]
		if okU && okS {
			u.cpuUser, u.cpuSystem, u.hasCPU = user/1e6, system/1e6, true
		}
	}
	if b, err := readSmall(filepath.Join(dir, "cpu.max")); err == nil {
		f := strings.Fields(string(b))
		if len(f) == 2 && f[0] != "max" {
			quota, err1 := strconv.ParseFloat(f[0], 64)
			period, err2 := strconv.ParseFloat(f[1], 64)
			if err1 == nil && err2 == nil && period > 0 {
				u.cpuLimit = quota / period
			}
		}
	}
	if current, err := number(filepath.Join(dir, "memory.current")); err == nil {
		inactive := 0.0
		if kv, err := keyValues(filepath.Join(dir, "memory.stat")); err == nil {
			inactive = kv["inactive_file"]
		}
		u.workingSet, u.hasMem = max(current-inactive, 0), true
		if limit, err := number(filepath.Join(dir, "memory.max")); err == nil {
			u.memLimit = limit
		}
	}
	if swap, err := number(filepath.Join(dir, "memory.swap.current")); err == nil {
		u.swap, u.hasSwap = swap, true
	}
	if pids, err := number(filepath.Join(dir, "pids.current")); err == nil {
		u.pids, u.hasPids = pids, true
	}
	if kv, err := keyValues(filepath.Join(dir, "memory.events")); err == nil {
		if n, ok := kv["oom_kill"]; ok {
			u.oomKills, u.hasOOM = n, true
		}
	}
	return u
}

// netDev sums the bytes of every interface but lo in the network namespace of process pid.
func netDev(proc string, pid int) (rx, tx float64, err error) {
	b, err := readSmall(filepath.Join(proc, strconv.Itoa(pid), "net", "dev"))
	if err != nil {
		return 0, 0, err
	}
	found := false
	for line := range strings.SplitSeq(string(b), "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok || strings.Contains(name, "|") {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		found = true
		if strings.TrimSpace(name) == "lo" {
			continue
		}
		r, err1 := strconv.ParseFloat(f[0], 64)
		t, err2 := strconv.ParseFloat(f[8], 64)
		if err1 != nil || err2 != nil {
			return 0, 0, fmt.Errorf("docker: net/dev: %q", line)
		}
		rx, tx = rx+r, tx+t
	}
	if !found {
		return 0, 0, errors.New("docker: net/dev has no interface")
	}
	return rx, tx, nil
}

// number reads a file holding one number; "max" is an error (no limit).
func number(path string) (float64, error) {
	b, err := readSmall(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
}

// keyValues reads "key value" lines.
func keyValues(path string) (map[string]float64, error) {
	b, err := readSmall(path)
	if err != nil {
		return nil, err
	}
	out := map[string]float64{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 2 {
			continue
		}
		if v, err := strconv.ParseFloat(f[1], 64); err == nil {
			out[f[0]] = v
		}
	}
	return out, nil
}

// readSmall reads at most maxFile bytes of a file that is not a symbolic link.
func readSmall(path string) ([]byte, error) { return readAtMost(path, maxFile) }

// readAtMost reads at most limit bytes of a file that is not a symbolic link.
func readAtMost(path string, limit int64) ([]byte, error) {
	f, err := openNoFollow(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("docker: %s is too large", path)
	}
	return b, nil
}

func openNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
}
