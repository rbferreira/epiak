// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package backup makes and restores password-encrypted backups (ADR-0007, spec 001 Story 4).
// A backup is a tar stream encrypted with age in passphrase mode, so the standard age tool opens
// it without Epiak (research R12). It is the only package that imports age.
package backup

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"filippo.io/age"
)

// Parts a backup can hold. Configuration is always included: history and metrics without the
// configuration they belong to cannot be restored meaningfully.
const (
	PartConfig  = "config"
	PartHistory = "history"
	PartMetrics = "metrics"
)

// Extension of backup files.
const Extension = ".epiak-backup"

// formatVersion is the layout of the archive itself.
const formatVersion = 1

// scryptWorkFactor sets age's key-derivation cost: 2^15 needs 32 MiB, which the 512 MB profile of
// ADR-0011 can afford; age's default of 2^18 needs 256 MiB.
const scryptWorkFactor = 15

// maxWorkFactor is the highest cost a restore accepts: age's own default, 2^18, 256 MiB. A crafted
// file asking for 2^22 would need 4 GiB before the password is even checked (spec 082, E13).
const maxWorkFactor = 18

// Errors a restore reports before changing anything (FR-025).
var (
	ErrWrongPassword = errors.New("backup: wrong password")
	ErrDamaged       = errors.New("backup: the file is damaged or not an Epiak backup")
	ErrNewer         = errors.New("backup: the file comes from a newer version of Epiak")
)

// Manifest describes a backup. It is the last entry of the archive.
type Manifest struct {
	Format        int               `json:"format"`
	EpiakVersion  string            `json:"epiak_version"`
	SchemaVersion int               `json:"schema_version"`
	CreatedAt     time.Time         `json:"created_at"`
	Kind          string            `json:"kind"`
	Parts         []string          `json:"parts"`
	Files         map[string]string `json:"files"` // archive path → SHA-256, hex
}

// Has reports whether the backup holds part.
func (m *Manifest) Has(part string) bool { return slices.Contains(m.Parts, part) }

// encrypt returns a writer that encrypts to dst with password.
func encrypt(dst io.Writer, password string) (io.WriteCloser, error) {
	r, err := age.NewScryptRecipient(password)
	if err != nil {
		return nil, fmt.Errorf("backup: %w", err)
	}
	r.SetWorkFactor(scryptWorkFactor)
	w, err := age.Encrypt(dst, r)
	if err != nil {
		return nil, fmt.Errorf("backup: encrypt: %w", err)
	}
	return w, nil
}

// pack writes every file under root into an encrypted tar at dst, then the manifest, and returns
// the manifest. Paths in the archive are relative to root with forward slashes.
func pack(dst io.Writer, root, password string, m Manifest) (Manifest, error) {
	enc, err := encrypt(dst, password)
	if err != nil {
		return m, err
	}
	tw := tar.NewWriter(enc)
	m.Files = map[string]string{}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		sum, err := addFile(tw, p, name)
		if err != nil {
			return err
		}
		m.Files[name] = sum
		return nil
	})
	if err != nil {
		return m, fmt.Errorf("backup: pack: %w", err)
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return m, err
	}
	if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(raw)), ModTime: m.CreatedAt}); err != nil {
		return m, fmt.Errorf("backup: pack: %w", err)
	}
	if _, err := tw.Write(raw); err != nil {
		return m, fmt.Errorf("backup: pack: %w", err)
	}
	if err := tw.Close(); err != nil {
		return m, fmt.Errorf("backup: pack: %w", err)
	}
	if err := enc.Close(); err != nil {
		return m, fmt.Errorf("backup: pack: %w", err)
	}
	return m, nil
}

func addFile(tw *tar.Writer, p, name string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: st.Size(), ModTime: st.ModTime()}); err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tw, h), f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// unpack decrypts src into dir and checks every file against the manifest. Nothing outside dir
// is written, whatever names the archive holds.
func unpack(src io.Reader, password, dir string, schemaVersion int) (*Manifest, error) {
	id, err := age.NewScryptIdentity(password)
	if err != nil {
		return nil, fmt.Errorf("backup: %w", err)
	}
	id.SetMaxWorkFactor(maxWorkFactor) // files made with age's own default open; a crafted cost does not
	plain, err := age.Decrypt(src, id)
	if err != nil {
		var nomatch *age.NoIdentityMatchError
		if errors.As(err, &nomatch) || errors.Is(err, age.ErrIncorrectIdentity) {
			return nil, ErrWrongPassword
		}
		return nil, fmt.Errorf("%w: %w", ErrDamaged, err)
	}
	tr := tar.NewReader(plain)
	sums := map[string]string{}
	var m *Manifest
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrDamaged, err)
		}
		name := path.Clean(hdr.Name)
		if hdr.Typeflag != tar.TypeReg || strings.HasPrefix(name, "../") || name == ".." || path.IsAbs(name) {
			return nil, fmt.Errorf("%w: unexpected entry %q", ErrDamaged, hdr.Name)
		}
		if name == "manifest.json" {
			m = &Manifest{}
			if err := json.NewDecoder(io.LimitReader(tr, 16<<20)).Decode(m); err != nil {
				return nil, fmt.Errorf("%w: manifest: %w", ErrDamaged, err)
			}
			continue
		}
		sum, err := extract(tr, filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrDamaged, err)
		}
		sums[name] = sum
	}
	if m == nil || m.Format != formatVersion {
		return nil, fmt.Errorf("%w: no manifest", ErrDamaged)
	}
	if m.SchemaVersion > schemaVersion {
		return nil, ErrNewer
	}
	if len(sums) != len(m.Files) {
		return nil, fmt.Errorf("%w: %d files, manifest lists %d", ErrDamaged, len(sums), len(m.Files))
	}
	for name, want := range m.Files {
		if sums[name] != want {
			return nil, fmt.Errorf("%w: checksum of %s", ErrDamaged, name)
		}
	}
	if !m.Has(PartConfig) {
		return nil, fmt.Errorf("%w: no configuration", ErrDamaged)
	}
	return m, nil
}

func extract(r io.Reader, dst string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", err
	}
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return hex.EncodeToString(h.Sum(nil)), err
}
