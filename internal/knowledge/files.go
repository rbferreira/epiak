// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"
	"golang.org/x/text/unicode/norm"

	"github.com/rbferreira/epiak/internal/db"
)

// Errors of the import.
var (
	ErrBadFile    = errors.New("knowledge: bad file")
	ErrStaleDiff  = errors.New("knowledge: changed since the preview")
	maxImportRows = 20000
)

// maxImportFile is the most bytes of one entry in an archive: its title and body are far shorter.
const maxImportFile = 1 << 20

// frontMatter is an entry's file header: every common and type field except the body (ADR-0015,
// Export and import as files).
type frontMatter struct {
	ID          int64      `yaml:"id,omitempty"`
	Type        string     `yaml:"type"`
	Title       string     `yaml:"title"`
	Status      string     `yaml:"status"`
	Origin      string     `yaml:"origin,omitempty"`
	Model       string     `yaml:"model,omitempty"`
	Subjects    []string   `yaml:"subjects"`
	Incidents   []int64    `yaml:"incidents,omitempty"`
	Symptom     string     `yaml:"symptom,omitempty"`
	Cause       string     `yaml:"cause,omitempty"`
	Fix         string     `yaml:"fix,omitempty"`
	When        string     `yaml:"when,omitempty"`
	Steps       string     `yaml:"steps,omitempty"`
	URL         string     `yaml:"url,omitempty"`
	Workaround  string     `yaml:"workaround,omitempty"`
	Until       string     `yaml:"until,omitempty"`
	Summary     string     `yaml:"summary,omitempty"`
	Impact      string     `yaml:"impact,omitempty"`
	FollowUps   string     `yaml:"follow_ups,omitempty"`
	CreatedBy   string     `yaml:"created_by,omitempty"`
	CreatedAt   *time.Time `yaml:"created_at,omitempty"`
	ConfirmedBy string     `yaml:"confirmed_by,omitempty"`
	ConfirmedAt *time.Time `yaml:"confirmed_at,omitempty"`
	UpdatedBy   string     `yaml:"updated_by,omitempty"`
	UpdatedAt   *time.Time `yaml:"updated_at,omitempty"`
}

// fieldPtrs maps the type fields of a front matter.
func (f *frontMatter) fieldPtrs() map[string]*string {
	return map[string]*string{"symptom": &f.Symptom, "cause": &f.Cause, "fix": &f.Fix, "when": &f.When, "steps": &f.Steps,
		"url": &f.URL, "workaround": &f.Workaround, "until": &f.Until, "summary": &f.Summary, "impact": &f.Impact,
		"follow_ups": &f.FollowUps}
}

// slug is a file-name form of a title: lowercase letters and digits, accents removed, at most 60.
func slug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range norm.NFD.String(strings.ToLower(title)) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 60 {
			break
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "entry"
	}
	return s
}

// Export writes the knowledge as a tar of Markdown files with front matter: confirmed entries,
// and drafts and archived ones when asked.
func (s *Store) Export(ctx context.Context, w io.Writer, drafts, archived bool) error {
	statuses := []any{Confirmed}
	if drafts {
		statuses = append(statuses, Draft)
	}
	if archived {
		statuses = append(statuses, Archived)
	}
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT `+entryColumns+` FROM knowledge_entries WHERE status IN (`+
		placeholders(len(statuses))+`) ORDER BY id`, statuses...)
	if err != nil {
		return fmt.Errorf("knowledge: export: %w", err)
	}
	var list []Entry
	for rows.Next() {
		e, err := s.scan(rows)
		if err != nil {
			_ = rows.Close()
			return err
		}
		list = append(list, e)
	}
	_ = rows.Close()
	if err := s.fill(ctx, list); err != nil {
		return err
	}
	tw := tar.NewWriter(w)
	now := s.Clock.Now()
	for _, e := range list {
		raw, err := entryFile(e)
		if err != nil {
			return err
		}
		name := fmt.Sprintf("knowledge/%s/%d-%s.md", e.Type, e.ID, slug(e.Title))
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(raw)), ModTime: now, Format: tar.FormatPAX}); err != nil {
			return err
		}
		if _, err := tw.Write(raw); err != nil {
			return err
		}
	}
	return tw.Close()
}

// entryFile is one entry as Markdown with YAML front matter.
func entryFile(e Entry) ([]byte, error) {
	fm := frontMatter{ID: e.ID, Type: e.Type, Title: e.Title, Status: e.Status, Origin: e.Origin, Model: e.Model,
		Subjects: e.Subjects, Incidents: e.Incidents, CreatedBy: e.CreatedBy, CreatedAt: utc(&e.CreatedAt),
		UpdatedAt: utc(&e.UpdatedAt), ConfirmedAt: utc(e.ConfirmedAt)}
	if e.ConfirmedBy != nil {
		fm.ConfirmedBy = *e.ConfirmedBy
	}
	if e.UpdatedBy != nil {
		fm.UpdatedBy = *e.UpdatedBy
	}
	for k, p := range fm.fieldPtrs() {
		*p = e.Fields[k]
	}
	head, err := yaml.Marshal(fm)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString("---\n")
	b.Write(head)
	b.WriteString("---\n")
	if e.Body != "" {
		b.WriteString("\n" + e.Body + "\n")
	}
	return b.Bytes(), nil
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// parsed is one file of an import.
type parsed struct {
	file string
	fm   frontMatter
	in   Input
}

func badFile(file, format string, args ...any) error {
	return fmt.Errorf("%w: %s: %s", ErrBadFile, file, fmt.Sprintf(format, args...))
}

// parse reads an import archive. Files outside knowledge/ are ignored and counted.
func parse(raw []byte) ([]parsed, int, error) {
	tr := tar.NewReader(bytes.NewReader(raw))
	var out []parsed
	ignored := 0
	seen := map[int64]string{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, 0, fmt.Errorf("%w: not a tar archive: %w", ErrBadFile, err)
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		if h.Typeflag != tar.TypeReg || !strings.HasPrefix(name, "knowledge/") || !strings.HasSuffix(name, ".md") {
			if h.Typeflag == tar.TypeReg {
				ignored++
			}
			continue
		}
		if len(out) == maxImportRows {
			return nil, 0, fmt.Errorf("%w: more than %d entries", ErrBadFile, maxImportRows)
		}
		if h.Size > maxImportFile { // a sparse member expands to its declared size
			return nil, 0, badFile(name, "more than %d bytes", maxImportFile)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, 0, badFile(name, "%v", err)
		}
		p, err := parseFile(name, data)
		if err != nil {
			return nil, 0, err
		}
		if p.fm.ID != 0 {
			if other, dup := seen[p.fm.ID]; dup {
				return nil, 0, badFile(name, "id %d is also in %s", p.fm.ID, other)
			}
			seen[p.fm.ID] = name
		}
		out = append(out, p)
	}
	return out, ignored, nil
}

func parseFile(name string, data []byte) (parsed, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return parsed{}, badFile(name, "no front matter")
	}
	head, body, ok := strings.Cut(rest, "\n---")
	if !ok {
		return parsed{}, badFile(name, "front matter not closed")
	}
	body = strings.TrimPrefix(body, "\n")
	var fm frontMatter
	dec := yaml.NewDecoder(strings.NewReader(head))
	dec.KnownFields(true)
	if err := dec.Decode(&fm); err != nil && !errors.Is(err, io.EOF) {
		return parsed{}, badFile(name, "%v", err)
	}
	if fm.Status == "" {
		fm.Status = Confirmed
	}
	if !slices.Contains([]string{Draft, Confirmed, Archived}, fm.Status) {
		return parsed{}, badFile(name, "status %q", fm.Status)
	}
	if fm.Origin == "" {
		fm.Origin = ByPerson
	}
	if !slices.Contains([]string{ByPerson, ByMechanical, ByAI}, fm.Origin) || (fm.Origin == ByAI) != (fm.Model != "") {
		return parsed{}, badFile(name, "origin %q with model %q", fm.Origin, fm.Model)
	}
	in := Input{Type: fm.Type, Title: fm.Title, Body: body, Subjects: fm.Subjects, Incidents: fm.Incidents,
		Fields: map[string]string{}, Model: fm.Model}
	for k, p := range fm.fieldPtrs() {
		if *p != "" {
			in.Fields[k] = *p
		}
	}
	if err := in.clean(fm.Status == Confirmed); err != nil {
		var fe *FieldError
		if errors.As(err, &fe) {
			return parsed{}, badFile(name, "%s: %s %v", fe.Field, fe.Code, fe.Params)
		}
		return parsed{}, badFile(name, "%v", err)
	}
	return parsed{file: name, fm: fm, in: in}, nil
}

// ImportDiff is what an import adds and changes.
type ImportDiff struct {
	Hash      string         `json:"hash"`
	Added     []ImportAdded  `json:"added"`
	Changed   []ImportChange `json:"changed"`
	Unchanged int            `json:"unchanged"`
	Ignored   int            `json:"ignored"`
}

// ImportAdded is an entry an import adds; ID is kept when the file has one that is free.
type ImportAdded struct {
	ID    *int64 `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
}

// ImportChange is an existing entry an import changes, with the names of what changes.
type ImportChange struct {
	ID     int64    `json:"id"`
	Title  string   `json:"title"`
	Fields []string `json:"fields"`
}

// plan compares parsed files with the base and hashes the file with the versions it touches.
func (s *Store) plan(ctx context.Context, raw []byte) ([]parsed, map[int64]Entry, ImportDiff, error) {
	files, ignored, err := parse(raw)
	if err != nil {
		return nil, nil, ImportDiff{}, err
	}
	d := ImportDiff{Added: []ImportAdded{}, Changed: []ImportChange{}, Ignored: ignored}
	cur := map[int64]Entry{}
	h := sha256.New()
	h.Write(raw)
	for _, p := range files {
		if p.fm.ID == 0 {
			d.Added = append(d.Added, ImportAdded{Type: p.in.Type, Title: p.in.Title})
			continue
		}
		e, err := s.Get(ctx, p.fm.ID)
		if errors.Is(err, ErrNotFound) {
			id := p.fm.ID
			d.Added = append(d.Added, ImportAdded{ID: &id, Type: p.in.Type, Title: p.in.Title})
			_, _ = fmt.Fprintf(h, "|%d:new", id)
			continue
		}
		if err != nil {
			return nil, nil, ImportDiff{}, err
		}
		cur[e.ID] = e
		_, _ = fmt.Fprintf(h, "|%d:%d", e.ID, e.Version)
		if fields := differences(e, p); len(fields) > 0 {
			d.Changed = append(d.Changed, ImportChange{ID: e.ID, Title: p.in.Title, Fields: fields})
		} else {
			d.Unchanged++
		}
	}
	d.Hash = hex.EncodeToString(h.Sum(nil))
	return files, cur, d, nil
}

// importStatus is the status a file gives an existing entry: never a draft made confirmed.
func importStatus(cur, file string) string {
	if cur == Draft && file == Confirmed {
		return Draft
	}
	return file
}

func differences(e Entry, p parsed) []string {
	var out []string
	if e.Type != p.in.Type {
		out = append(out, "type")
	}
	if e.Title != p.in.Title {
		out = append(out, "title")
	}
	if strings.TrimSpace(e.Body) != p.in.Body {
		out = append(out, "body")
	}
	if !maps.Equal(e.Fields, p.in.Fields) {
		out = append(out, "fields")
	}
	if !slices.Equal(e.Subjects, p.in.Subjects) {
		out = append(out, "subjects")
	}
	if !slices.Equal(e.Incidents, sortedIDs(p.in.Incidents)) {
		out = append(out, "incidents")
	}
	if e.Status != importStatus(e.Status, p.fm.Status) {
		out = append(out, "status")
	}
	return out
}

func sortedIDs(ids []int64) []int64 {
	out := slices.Clone(ids)
	slices.Sort(out)
	if out == nil {
		out = []int64{}
	}
	return out
}

// Preview says what importing raw would add and change.
func (s *Store) Preview(ctx context.Context, raw []byte) (ImportDiff, error) {
	_, _, d, err := s.plan(ctx, raw)
	return d, err
}

// Apply imports raw if nothing changed since the preview that gave hash, in one transaction.
func (s *Store) Apply(ctx context.Context, raw []byte, hash, by string) (ImportDiff, error) {
	files, cur, d, err := s.plan(ctx, raw)
	if err != nil {
		return ImportDiff{}, err
	}
	if d.Hash != hash {
		return ImportDiff{}, ErrStaleDiff
	}
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		for _, p := range files {
			e, exists := cur[p.fm.ID]
			if !exists {
				if err := s.importNew(ctx, tx, p, by); err != nil {
					return err
				}
				continue
			}
			if len(differences(e, p)) == 0 {
				continue
			}
			res, err := tx.ExecContext(ctx, `UPDATE knowledge_entries SET status = ?, version = version + 1 WHERE id = ? AND version = ?`,
				importStatus(e.Status, p.fm.Status), e.ID, e.Version)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrStaleDiff
			}
			if err := s.write(ctx, tx, e.ID, p.in, by); err != nil {
				return err
			}
			if e.Status == Draft && importStatus(e.Status, p.fm.Status) != Draft {
				if _, err := tx.ExecContext(ctx, `UPDATE knowledge_entries SET root = '' WHERE id = ?`, e.ID); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return ImportDiff{}, err
	}
	return d, nil
}

// importNew adds a file's entry, keeping its id when it has one, its origin and its people.
func (s *Store) importNew(ctx context.Context, tx *sql.Tx, p parsed, by string) error {
	fm := p.fm
	created, updated := s.Clock.Now(), s.Clock.Now()
	if fm.CreatedAt != nil {
		created = *fm.CreatedAt
	}
	if fm.UpdatedAt != nil {
		updated = *fm.UpdatedAt
	}
	createdBy := fm.CreatedBy
	if createdBy == "" {
		createdBy = by
	}
	var confirmedBy, confirmedAt any
	if fm.Status != Draft {
		confirmedBy, confirmedAt = by, db.FormatTime(s.Clock.Now())
		if fm.ConfirmedBy != "" {
			confirmedBy = fm.ConfirmedBy
		}
		if fm.ConfirmedAt != nil {
			confirmedAt = db.FormatTime(*fm.ConfirmedAt)
		}
	}
	var id any
	if fm.ID != 0 {
		id = fm.ID
	}
	fields, _ := json.Marshal(p.in.Fields)
	res, err := tx.ExecContext(ctx, `INSERT INTO knowledge_entries (id, type, title, body, fields, fields_text, until, status,
		origin, model, created_by, created_at, confirmed_by, confirmed_at, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, p.in.Type, p.in.Title, p.in.Body, string(fields), fieldsText(p.in.Type, p.in.Fields), until(p.in), fm.Status,
		fm.Origin, p.in.Model, createdBy, db.FormatTime(created), confirmedBy, confirmedAt, by, db.FormatTime(updated))
	if err != nil {
		return fmt.Errorf("knowledge: import %s: %w", p.file, err)
	}
	newID, _ := res.LastInsertId()
	return s.link(ctx, tx, newID, p.in)
}
