// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

// archive builds a tar from name → content.
func archive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(content))
	}
	_ = tw.Close()
	return b.Bytes()
}

func names(t *testing.T, raw []byte) map[string]string {
	t.Helper()
	out := map[string]string{}
	tr := tar.NewReader(bytes.NewReader(raw))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(tr)
		out[h.Name] = string(data)
	}
}

func TestExportImportRoundTrip(t *testing.T) {
	s, _ := newStore(t)
	res, _ := s.Create(ctx, alex, Input{Type: Resolution, Title: "Janela de manutenção do NAS", Body: "Reboot first.\n\nThen check.",
		Subjects: []string{"host:nas", "label:role=storage"}, Incidents: []int64{4, 2},
		Fields: map[string]string{"symptom": "no reply", "fix": "reboot the NIC"}})
	draft, _ := s.Create(ctx, alex, Input{Type: Note, Title: "draft note", Subjects: []string{Any}, Status: Draft})
	var buf bytes.Buffer
	if err := s.Export(ctx, &buf, false, false); err != nil {
		t.Fatal(err)
	}
	files := names(t, buf.Bytes())
	if len(files) != 1 {
		t.Fatalf("confirmed only: %v", files)
	}
	body, ok := files["knowledge/resolution/1-janela-de-manutencao-do-nas.md"]
	if !ok || !strings.HasPrefix(body, "---\nid: 1\ntype: resolution\n") || !strings.Contains(body, "fix: reboot the NIC") ||
		!strings.HasSuffix(body, "---\n\nReboot first.\n\nThen check.\n") {
		t.Fatalf("file:\n%s", body)
	}
	buf.Reset()
	if err := s.Export(ctx, &buf, true, true); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	if len(names(t, raw)) != 2 {
		t.Error("drafts not exported on request")
	}

	// The same file into the same base: nothing to do.
	d, err := s.Preview(ctx, raw)
	if err != nil || len(d.Added) != 0 || len(d.Changed) != 0 || d.Unchanged != 2 {
		t.Fatalf("preview of the same file: %+v %v", d, err)
	}

	// Into an empty base: everything, ids and statuses kept.
	other, _ := newStore(t)
	d, err = other.Preview(ctx, raw)
	if err != nil || len(d.Added) != 2 {
		t.Fatalf("preview into empty: %+v %v", d, err)
	}
	if _, err := other.Apply(ctx, raw, d.Hash, "admin"); err != nil {
		t.Fatal(err)
	}
	got, err := other.Get(ctx, res.ID)
	if err != nil || got.Title != res.Title || got.Body != res.Body || got.Fields["fix"] != "reboot the NIC" ||
		strings.Join(got.Subjects, ",") != "host:nas,label:role=storage" || len(got.Incidents) != 2 || got.Status != Confirmed {
		t.Errorf("imported %+v %v", got, err)
	}
	if g, _ := other.Get(ctx, draft.ID); g.Status != Draft {
		t.Errorf("an imported draft became %s", g.Status)
	}
	if list, _, _ := other.List(ctx, Filter{Query: "manutencao"}); len(list) != 1 {
		t.Error("imported entry not searchable")
	}
}

func TestImportChangesAndRefusals(t *testing.T) {
	s, _ := newStore(t)
	e, _ := s.Create(ctx, alex, Input{Type: Note, Title: "old title", Subjects: []string{"host:nas"}})
	d0, _ := s.Create(ctx, alex, Input{Type: Note, Title: "a draft", Subjects: []string{"host:nas"}, Status: Draft})
	edit := archive(t, map[string]string{
		"knowledge/note/1-old-title.md": "---\nid: 1\ntype: note\ntitle: new title\nstatus: confirmed\nsubjects: [host:nas]\n---\n",
		// A file saying confirmed never confirms a draft.
		"knowledge/note/2-a-draft.md": "---\nid: 2\ntype: note\ntitle: a draft\nstatus: confirmed\nsubjects: [host:nas]\n---\n",
		"knowledge/note/new.md":       "---\ntype: note\ntitle: no id\nsubjects: [epiak:any]\n---\nBody.\n",
		"README.md":                   "ignored",
	})
	d, err := s.Preview(ctx, edit)
	if err != nil || len(d.Changed) != 1 || d.Changed[0].ID != e.ID || strings.Join(d.Changed[0].Fields, ",") != "title" ||
		len(d.Added) != 1 || d.Added[0].ID != nil || d.Unchanged != 1 || d.Ignored != 1 {
		t.Fatalf("preview %+v %v", d, err)
	}
	if _, err := s.Apply(ctx, edit, "stale", "admin"); !errors.Is(err, ErrStaleDiff) {
		t.Errorf("wrong hash: %v", err)
	}
	if _, err := s.Apply(ctx, edit, d.Hash, "admin"); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.Get(ctx, e.ID); g.Title != "new title" || g.Version != 2 {
		t.Errorf("changed %+v", g)
	}
	if g, _ := s.Get(ctx, d0.ID); g.Status != Draft {
		t.Errorf("draft became %s", g.Status)
	}

	// Anything wrong in any file: nothing is imported, and the message names the file.
	for name, content := range map[string]string{
		"knowledge/note/9-x.md":  "---\nid: 9\ntype: note\ntitle: x\nsubjects: [host:nas]\ncolour: red\n---\n",
		"knowledge/note/10-x.md": "---\ntype: runbook\ntitle: x\nsubjects: [host:nas]\n---\n",
		"knowledge/note/11-x.md": "no front matter",
		// A member over a megabyte is refused before it is read: a sparse one declares more than it holds.
		"knowledge/note/12-x.md": "---\ntype: note\ntitle: x\nsubjects: [host:nas]\n---\n" + strings.Repeat("a", maxImportFile),
	} {
		bad := archive(t, map[string]string{"knowledge/note/8-ok.md": "---\ntype: note\ntitle: fine\nsubjects: [host:nas]\n---\n", name: content})
		_, err := s.Preview(ctx, bad)
		if !errors.Is(err, ErrBadFile) || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if list, total, _ := s.List(ctx, Filter{Query: "fine"}); total != 0 {
		t.Errorf("a refused import left %v", list)
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Janela de manutenção do NAS": "janela-de-manutencao-do-nas",
		"  ¿Qué?  ":                   "que",
		"!!!":                         "entry",
		strings.Repeat("a", 80):       strings.Repeat("a", 60),
	} {
		if got := slug(in); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
}
