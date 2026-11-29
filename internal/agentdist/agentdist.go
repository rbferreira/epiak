// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package agentdist serves what a host needs to install the agent (spec 003, research R5 and R6):
// the install script and the agent binaries of the server's own version, kept in <data>/agents/
// and checked against the checksums the server binary carries.
package agentdist

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

//go:embed install.sh
var installScript []byte

// checksums.txt lists the agent binaries of this version, as `sha256sum` prints them. The release
// workflow writes it before building the server; in a development build it is empty, and the
// server serves whatever agent builds are in the directory (research R6).
//
//go:embed checksums.txt
var embeddedChecksums []byte

// FileName is the name of an architecture's binary, in the directory and on the release.
func FileName(arch string) string { return "epiak-agent-linux-" + arch }

// ErrMissing means the binary for an architecture is not in the directory, or does not match.
var ErrMissing = errors.New("agentdist: agent binary missing")

// Dist serves the install script and the binaries in Dir.
type Dist struct {
	Dir string
	Log *slog.Logger

	want map[string]string // file name -> expected SHA-256, empty in a development build

	mu       sync.Mutex
	cache    map[string]cached
	fetching atomic.Bool
}

type cached struct {
	size  int64
	mtime time.Time
	sum   string
}

// New returns a Dist for dir, with the checksums embedded in this build.
func New(dir string, log *slog.Logger) *Dist {
	d := &Dist{Dir: dir, Log: log, want: parseChecksums(embeddedChecksums), cache: map[string]cached{}}
	if len(d.want) == 0 {
		log.Info("development build: serving the agent binaries found in the directory, with computed checksums", "dir", dir)
	}
	return d
}

// parseChecksums reads `sha256sum` output: "<hex>  <file name>" per line.
func parseChecksums(b []byte) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && len(fields[0]) == 64 {
			out[strings.TrimPrefix(fields[1], "*")] = strings.ToLower(fields[0])
		}
	}
	return out
}

// Development reports whether this build has no embedded checksums.
func (d *Dist) Development() bool { return len(d.want) == 0 }

// Checksum returns the SHA-256 of the architecture's binary, or ErrMissing when the file is absent
// or, in a release build, does not match the embedded checksum.
func (d *Dist) Checksum(arch string) (string, error) {
	name := FileName(arch)
	path := filepath.Join(d.Dir, name)
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", ErrMissing
	}
	d.mu.Lock()
	c, ok := d.cache[name]
	d.mu.Unlock()
	if !ok || c.size != info.Size() || !c.mtime.Equal(info.ModTime()) {
		sum, err := fileSum(path)
		if err != nil {
			return "", fmt.Errorf("agentdist: %w", err)
		}
		c = cached{size: info.Size(), mtime: info.ModTime(), sum: sum}
		d.mu.Lock()
		d.cache[name] = c
		d.mu.Unlock()
	}
	if want, ok := d.want[name]; len(d.want) > 0 && (!ok || want != c.sum) {
		d.Log.Warn("agent binary does not match this version's checksum; not serving it", "file", path)
		return "", ErrMissing
	}
	return c.sum, nil
}

// Missing lists the file names of the architectures the server cannot serve.
func (d *Dist) Missing() []string {
	var out []string
	for _, arch := range agentproto.Arches {
		if _, err := d.Checksum(arch); err != nil {
			out = append(out, FileName(arch))
		}
	}
	return out
}

func fileSum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Register adds the install script and the download routes. They need no authentication: the
// binary is public, and the token in the install command is what enrolls a host.
func (d *Dist) Register(handle func(pattern string, h http.Handler)) {
	handle("GET "+agentproto.PathInstallScript, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(installScript)
	}))
	handle("GET "+agentproto.PathDownload+"{file}", http.HandlerFunc(d.download))
}

func (d *Dist) download(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	name, wantSum := strings.CutSuffix(file, ".sha256")
	arch, ok := strings.CutPrefix(name, "linux-")
	if !ok || (arch != "amd64" && arch != "arm64") {
		http.NotFound(w, r)
		return
	}
	sum, err := d.Checksum(arch)
	if errors.Is(err, ErrMissing) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprintf(w, `{"code":%q}`+"\n", agentproto.CodeAgentBinariesMissing)
		return
	}
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if wantSum {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = fmt.Fprintln(w, sum)
		return
	}
	f, err := os.Open(filepath.Join(d.Dir, FileName(arch)))
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Checksum-Sha256", sum)
	http.ServeContent(w, r, FileName(arch), info.ModTime(), f)
}
