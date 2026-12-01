// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package system

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// touch writes a file (or makes a directory) and gives it a modification time.
func (tr *tree) touch(rel string, at time.Time) {
	tr.t.Helper()
	p := filepath.Join(tr.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		tr.t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		tr.t.Fatal(err)
	}
	if err := os.Chtimes(p, at, at); err != nil {
		tr.t.Fatal(err)
	}
}

// RHEL 9 keeps its database in /var/lib/rpm/rpmdb.sqlite and never changes the directory's own
// time when it writes to it, and every run of dnf (--cacheonly included) changes the time of
// /var/cache/dnf. Neither may decide whether the lists are fresh or whether the packages changed.
func TestDnfSignatureAndListsFollowTheFiles(t *testing.T) {
	made := t0.Add(-48 * time.Hour)
	checked := t0.Add(-3 * time.Hour)
	cases := []struct {
		name      string
		change    func(tr *tree)
		sigChange bool
		lists     time.Time
	}{
		{"nothing changed", func(tr *tree) {}, false, checked},
		{"dnf ran with --cacheonly: only the cache directory's time moved", func(tr *tree) {
			_ = os.Chtimes(filepath.Join(tr.root, "var/cache/dnf"), t0, t0)
		}, false, checked},
		{"a package was installed: the database file was written, its directory was not", func(tr *tree) {
			tr.touch("var/lib/rpm/rpmdb.sqlite", t0)
		}, true, checked},
		{"@System.solv was rewritten: the installed set's cache, not a list", func(tr *tree) {
			tr.touch("var/cache/dnf/@System.solv", t0)
		}, false, checked},
		{"the shared-memory side file of the database moved on a read", func(tr *tree) {
			tr.touch("var/lib/rpm/rpmdb.sqlite-shm", t0)
		}, false, checked},
		{"the makecache timer checked the repositories", func(tr *tree) {
			tr.touch("var/cache/dnf/last_makecache", t0)
		}, true, t0},
		{"a repository's metadata was downloaded", func(tr *tree) {
			tr.touch("var/cache/dnf/baseos-09b2e93483836b7c/repodata/repomd.xml", t0)
		}, true, t0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := newTree(t)
			tr.touch("var/lib/rpm/rpmdb.sqlite", made)
			tr.touch("var/lib/rpm/rpmdb.sqlite-shm", made)
			tr.touch("var/cache/dnf/baseos.solv", made)
			tr.touch("var/cache/dnf/@System.solv", made)
			tr.touch("var/cache/dnf/last_makecache", checked)
			tr.touch("var/cache/dnf/baseos-09b2e93483836b7c/repodata/repomd.xml", made)
			u := New(tr.opts()).upd
			before := u.signature(dnf)
			c.change(tr)
			if got := u.signature(dnf) != before; got != c.sigChange {
				t.Errorf("signature changed = %v, want %v", got, c.sigChange)
			}
			if got := u.listsTime(dnf); !got.Equal(c.lists) {
				t.Errorf("lists time = %v, want %v", got, c.lists)
			}
		})
	}
}
