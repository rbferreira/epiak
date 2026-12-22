// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/notify"
)

// Incident is what the draft filter and the mechanical draft read of a resolved incident.
type Incident struct {
	ID          int64
	Root        string
	RootName    string
	Reason      string
	Maintenance bool // opened in maintenance and never notified
	Notified    bool
	AckBy       string
	AckAt       *time.Time
	OpenedAt    time.Time
	ResolvedAt  time.Time
	Resolution  string
}

// Qualifies is ADR-0015's filter: whether a resolved incident writes a draft. The notification
// renderer uses it too, so the "what fixed it?" link appears exactly when a draft will exist
// (research R3, R6). actionRan says whether an agent action ran on the incident's host while it
// was open.
func Qualifies(inc Incident, threshold time.Duration, actionRan bool) bool {
	switch {
	case strings.HasSuffix(inc.Root, "/blips"): // micro-outages
		return false
	case inc.Maintenance && !inc.Notified:
		return false
	case inc.Resolution != "recovered":
		return false // merged, removed, no data
	case inc.ResolvedAt.Sub(inc.OpenedAt) < threshold && inc.AckAt == nil && !actionRan:
		return false
	}
	return true
}

// Drafter writes a draft when an incident resolves (research R3). It runs beside the incident
// engine, reading the resolved incidents after its cursor.
type Drafter struct {
	Store     *Store
	Catalog   *i18n.Catalog
	Graph     func() []inventory.Node
	Threshold func(ctx context.Context) (time.Duration, error)
	Reason    func(lang, reason string) string // the failure reason in words, as messages say it
	Name      func(lang, name string) string   // an object's coded name ("@code|param") in words
	Audit     *audit.Log                       // nil: not recorded
	Changed   func(id int64)                   // a draft was written; nil: nobody told
	Log       *slog.Logger
	// Held says, in lang, that a watched fix of the incident held and for how long, and what the
	// person said they did (spec 090); "" when no watch of it held. nil: nothing is said.
	Held func(ctx context.Context, lang string, incident int64) (line, note string)

	once  sync.Once
	nudge chan struct{}

	// seen are the incidents of the look-back window already looked at, by when they resolved: what
	// a pass does not look at twice. A restart forgets them, and looks at the window once more.
	mu   sync.Mutex
	seen map[int64]time.Time
}

// lookBack is how far behind the cursor a pass looks again: a result delivered late can resolve an
// incident at a time before one already drafted, and the cursor, which is an event time, would
// have passed it (#562).
const lookBack = time.Hour

func (d *Drafter) ch() chan struct{} {
	d.once.Do(func() { d.nudge = make(chan struct{}, 1) })
	return d.nudge
}

// pollEvery is how often the drafter looks without being nudged.
const pollEvery = 10 * time.Second

// fixWindow is how long before a recovery an agent action counts as the proposed fix.
const fixWindow = 10 * time.Minute

// Nudge makes the drafter look now; it never blocks.
func (d *Drafter) Nudge() {
	select {
	case d.ch() <- struct{}{}:
	default:
	}
}

// Run drafts until ctx ends.
func (d *Drafter) Run(ctx context.Context) {
	nudge := d.ch()
	t := d.Store.Clock.NewTicker(pollEvery)
	defer t.Stop()
	for {
		if _, err := d.Step(ctx); err != nil && ctx.Err() == nil {
			d.Log.Error("knowledge drafts failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C():
		case <-nudge:
		}
	}
}

// Step drafts every incident resolved since the cursor, and every one resolved within the look-back
// window before it that it has not looked at, one transaction each, and reports how many drafts it
// wrote or grew.
func (d *Drafter) Step(ctx context.Context) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	threshold, err := d.Threshold(ctx)
	if err != nil {
		return 0, err
	}
	lang := d.language(ctx)
	g := (&Retriever{Graph: d.Graph}).graph()
	written := 0
	cursor, err := d.Store.cursorAt(ctx)
	if err != nil {
		return 0, err
	}
	from := cursor.Add(-lookBack)
	if d.seen == nil {
		d.seen = map[int64]time.Time{}
	}
	for id, at := range d.seen {
		if at.Before(from) {
			delete(d.seen, id)
		}
	}
	after, afterID := db.FormatTime(from), int64(0) // where this pass is: it walks forward from the window
	for {
		incs, err := d.Store.resolvedAfter(ctx, after, afterID, 100)
		if err != nil || len(incs) == 0 {
			return written, err
		}
		for _, inc := range incs {
			after, afterID = db.FormatTime(inc.ResolvedAt), inc.ID
			if _, ok := d.seen[inc.ID]; ok {
				continue
			}
			id, err := d.draft(ctx, g, inc, threshold, lang)
			if err != nil {
				return written, err
			}
			d.seen[inc.ID] = inc.ResolvedAt
			if id != 0 {
				written++
				if d.Audit != nil {
					_ = d.Audit.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: DrafterName, Action: "knowledge.draft",
						Object: fmt.Sprintf("knowledge:%d", id), Detail: map[string]any{"incident": inc.ID}})
				}
				if d.Changed != nil {
					d.Changed(id)
				}
			}
		}
	}
}

// language is the oldest enabled administrator's, the closest Epiak has to an installation
// language (research R3).
func (d *Drafter) language(ctx context.Context) string {
	var lang sql.NullString
	_ = d.Store.DB.Read().QueryRowContext(ctx, `SELECT language FROM users WHERE role = 'admin' AND disabled = 0
		ORDER BY id LIMIT 1`).Scan(&lang)
	if lang.String == "" {
		return i18n.Default
	}
	return lang.String
}

const incidentColumns = `id, root, root_name, reason, maintenance, notified, IFNULL(acknowledged_by, ''),
	acknowledged_at, opened_at, resolved_at, IFNULL(resolution, '')`

func scanIncident(row scanner) (Incident, error) {
	var inc Incident
	var ackAt sql.NullString
	var opened, resolved string
	if err := row.Scan(&inc.ID, &inc.Root, &inc.RootName, &inc.Reason, &inc.Maintenance, &inc.Notified, &inc.AckBy,
		&ackAt, &opened, &resolved, &inc.Resolution); err != nil {
		return Incident{}, err
	}
	inc.OpenedAt, _ = db.ParseTime(opened)
	inc.ResolvedAt, _ = db.ParseTime(resolved)
	if ackAt.Valid {
		t, _ := db.ParseTime(ackAt.String)
		inc.AckAt = &t
	}
	return inc, nil
}

// cursorAt is the resolution time of the last incident the drafter has drafted.
func (s *Store) cursorAt(ctx context.Context) (time.Time, error) {
	var at string
	if err := s.DB.Read().QueryRowContext(ctx, `SELECT resolved_at FROM knowledge_cursor WHERE id = 1`).Scan(&at); err != nil {
		return time.Time{}, fmt.Errorf("knowledge: cursor: %w", err)
	}
	return db.ParseTime(at)
}

// resolvedAfter returns incidents resolved after (at, id), in order.
func (s *Store) resolvedAfter(ctx context.Context, at string, id int64, limit int) ([]Incident, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT `+incidentColumns+` FROM incidents
		WHERE resolved_at IS NOT NULL AND (resolved_at > ? OR (resolved_at = ? AND id > ?))
		ORDER BY resolved_at, id LIMIT ?`, at, at, id, limit)
	if err != nil {
		return nil, fmt.Errorf("knowledge: resolved incidents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Incident
	for rows.Next() {
		inc, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inc)
	}
	return out, rows.Err()
}

// actionRun is an agent action of spec 003.
type actionRun struct {
	action, state string
	requested     time.Time
	finished      *time.Time
}

// actions are the agent actions requested on host while inc was open.
func (s *Store) actions(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, host string, inc Incident) ([]actionRun, error) {
	if host == "" {
		return nil, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT action, state, requested_at, finished_at FROM action_runs
		WHERE host = ? AND requested_at >= ? AND requested_at <= ? ORDER BY requested_at`,
		host, db.FormatTime(inc.OpenedAt), db.FormatTime(inc.ResolvedAt))
	if err != nil {
		return nil, fmt.Errorf("knowledge: actions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []actionRun
	for rows.Next() {
		var a actionRun
		var req string
		var fin sql.NullString
		if err := rows.Scan(&a.action, &a.state, &req, &fin); err != nil {
			return nil, err
		}
		a.requested, _ = db.ParseTime(req)
		if fin.Valid {
			t, _ := db.ParseTime(fin.String)
			a.finished = &t
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// draft writes or grows the draft of one resolved incident and moves the cursor, in one
// transaction. It returns the draft's id, or 0 when the incident does not qualify.
func (d *Drafter) draft(ctx context.Context, g graph, inc Incident, threshold time.Duration, lang string) (int64, error) {
	s := d.Store
	host := strings.TrimPrefix(g.hostOf(inc.Root), "host:")
	var id int64
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		// The cursor only moves forward: an incident of the look-back window is behind it.
		if _, err := tx.ExecContext(ctx, `UPDATE knowledge_cursor SET resolved_at = ?, incident_id = ? WHERE id = 1
			AND (resolved_at < ? OR (resolved_at = ? AND incident_id < ?))`,
			db.FormatTime(inc.ResolvedAt), inc.ID, db.FormatTime(inc.ResolvedAt), db.FormatTime(inc.ResolvedAt), inc.ID); err != nil {
			return err
		}
		acts, err := s.actions(ctx, tx, host, inc)
		if err != nil {
			return err
		}
		if !Qualifies(inc, threshold, len(acts) > 0) {
			return nil
		}
		var edited sql.NullString
		var body string
		err = tx.QueryRowContext(ctx, `SELECT id, updated_by, body FROM knowledge_entries WHERE root = ? AND status = 'draft'`,
			inc.Root).Scan(&id, &edited, &body)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			in, err := d.compose(ctx, tx, host, []int64{inc.ID}, lang)
			if err != nil {
				return err
			}
			id, err = s.insert(ctx, tx, in, Draft, ByMechanical, inc.Root, DrafterName)
			return err
		case err != nil:
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO knowledge_incidents (entry_id, incident_id) VALUES (?, ?)`, id, inc.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			id = 0 // already drafted: a repeated cursor
			return nil
		}
		now := db.FormatTime(s.Clock.Now())
		if edited.Valid {
			// A person changed it: add a line, never rewrite what they typed.
			line, _, err := d.line(ctx, tx, host, inc, lang)
			if err != nil {
				return err
			}
			body = clip(body+"\n"+line, maxBody)
			_, err = tx.ExecContext(ctx, `UPDATE knowledge_entries SET body = ?, updated_at = ?, version = version + 1 WHERE id = ?`,
				body, now, id)
			return err
		}
		ids, err := incidentsOf(ctx, tx, id)
		if err != nil {
			return err
		}
		in, err := d.compose(ctx, tx, host, ids, lang)
		if err != nil {
			return err
		}
		if err := s.write(ctx, tx, id, in, ""); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE knowledge_entries SET updated_by = NULL, updated_at = ?, version = version + 1 WHERE id = ?`, now, id)
		return err
	})
	return id, err
}

func incidentsOf(ctx context.Context, tx *sql.Tx, entry int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT incident_id FROM knowledge_incidents WHERE entry_id = ? ORDER BY incident_id`, entry)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// compose writes the mechanical draft of an object's incidents, oldest first: a resolution whose
// symptom is the latest failure reason and whose body has a line per incident (research R3).
func (d *Drafter) compose(ctx context.Context, tx *sql.Tx, host string, ids []int64, lang string) (Input, error) {
	var lines []string
	var last Incident
	fix := ""
	// Only the latest incidents are read and written as lines: a flapping check would otherwise cost
	// a read of all of its history at each resolution, and its body, cut at the end, would stop
	// showing the new ones. Every incident stays linked to the draft.
	for _, id := range ids[max(0, len(ids)-maxIncidents):] {
		inc, err := scanIncident(tx.QueryRowContext(ctx, `SELECT `+incidentColumns+` FROM incidents WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			continue // no longer in history
		}
		if err != nil {
			return Input{}, err
		}
		line, f, err := d.line(ctx, tx, host, inc, lang)
		if err != nil {
			return Input{}, err
		}
		lines = append(lines, line)
		if f != "" {
			fix = f
		}
		last = inc
	}
	symptom := d.reason(lang, last.Reason)
	fields := map[string]string{"symptom": clip(symptom, maxField)}
	if fix != "" {
		fields["fix"] = fix
	}
	return Input{
		Type: Resolution, Title: clip(d.name(lang, last.RootName)+": "+symptom, maxTitle), Body: clip(strings.Join(lines, "\n"), maxBody),
		Fields: fields, Subjects: []string{last.Root}, Incidents: ids,
	}, nil
}

// name words an object's coded name ("@linux_swap_used|web1"); any other name is returned as it is.
func (d *Drafter) name(lang, name string) string {
	if d.Name != nil {
		return d.Name(lang, name)
	}
	return name
}

func (d *Drafter) reason(lang, reason string) string {
	if d.Reason != nil {
		if r := d.Reason(lang, reason); r != "" {
			return r
		}
	}
	if reason == "" {
		return d.Catalog.Message(lang, "knowledge_draft_no_reason", nil)
	}
	return reason
}

// line is one incident's account, and the fix it proposes: an action that finished on the host
// shortly before the recovery.
func (d *Drafter) line(ctx context.Context, tx *sql.Tx, host string, inc Incident, lang string) (string, string, error) {
	msg := func(code string, p map[string]any) string { return d.Catalog.Message(lang, code, p) }
	loc := time.UTC
	if d.Store.Location != nil {
		loc = d.Store.Location()
	}
	day := inc.OpenedAt.In(loc).Format(time.DateOnly)
	// at writes the opening with its date and zone, and later times of the same day as hours only:
	// the account is read beside UTC times in a context bundle.
	at := func(t time.Time) string {
		if t = t.In(loc); t.Format(time.DateOnly) == day && !t.Equal(inc.OpenedAt) {
			return t.Format("15:04")
		}
		return t.Format("2006-01-02 15:04 MST")
	}
	parts := []string{msg("knowledge_draft_opened", map[string]any{"id": inc.ID, "at": at(inc.OpenedAt),
		"duration": notify.Duration(inc.ResolvedAt.Sub(inc.OpenedAt))})}
	impacted, err := impactNames(ctx, tx, inc.ID)
	if err != nil {
		return "", "", err
	}
	if len(impacted) > 0 {
		list := impacted
		if len(list) > 5 {
			list = append(list[:5:5], fmt.Sprintf("+%d", len(impacted)-5))
		}
		for i, n := range list {
			list[i] = d.name(lang, n)
		}
		parts = append(parts, msg("knowledge_draft_impacted", map[string]any{"list": strings.Join(list, ", ")}))
	}
	if inc.AckAt != nil {
		parts = append(parts, msg("knowledge_draft_taken", map[string]any{"who": inc.AckBy, "at": at(*inc.AckAt)}))
	}
	acts, err := d.Store.actions(ctx, tx, host, inc)
	if err != nil {
		return "", "", err
	}
	fix := ""
	for _, a := range acts {
		parts = append(parts, msg("knowledge_draft_action", map[string]any{"action": a.action, "host": host, "state": a.state,
			"at": at(a.requested)}))
		if a.state == "done" && a.finished != nil && !a.finished.After(inc.ResolvedAt) && inc.ResolvedAt.Sub(*a.finished) <= fixWindow {
			fix = msg("knowledge_draft_fix", map[string]any{"action": a.action, "host": host})
		}
	}
	parts = append(parts, msg("knowledge_draft_recovered", map[string]any{"at": at(inc.ResolvedAt)}))
	if d.Held != nil {
		if held, note := d.Held(ctx, lang, inc.ID); held != "" {
			parts = append(parts, held)
			if note != "" {
				parts = append(parts, msg("knowledge_draft_done", map[string]any{"note": note}))
				fix = clip(note, maxField) // what the person did, which the watch showed held
			}
		}
	}
	return "- " + strings.Join(parts, " · "), fix, nil
}

// Refresh writes again the draft of an incident whose watched fix held after the draft was written
// (spec 090, FR-020): a draft nobody edited is composed again, one a person edited gets a line.
// An incident without a draft yet gets it, with the line, when it resolves.
func (d *Drafter) Refresh(ctx context.Context, incidentID int64) error {
	s := d.Store
	lang := d.language(ctx)
	g := (&Retriever{Graph: d.Graph}).graph()
	var id int64
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		var edited sql.NullString
		var body, root string
		err := tx.QueryRowContext(ctx, `SELECT e.id, e.updated_by, e.body, IFNULL(e.root, '') FROM knowledge_entries e
			JOIN knowledge_incidents ki ON ki.entry_id = e.id WHERE ki.incident_id = ? AND e.status = 'draft' AND e.type = 'resolution'
			ORDER BY e.id LIMIT 1`, incidentID).Scan(&id, &edited, &body, &root)
		if errors.Is(err, sql.ErrNoRows) {
			id = 0
			return nil
		}
		if err != nil {
			return err
		}
		host := strings.TrimPrefix(g.hostOf(root), "host:")
		now := db.FormatTime(s.Clock.Now())
		if edited.Valid {
			if d.Held == nil {
				return nil
			}
			held, note := d.Held(ctx, lang, incidentID)
			if held == "" {
				id = 0
				return nil
			}
			line := fmt.Sprintf("- #%d · %s", incidentID, held)
			if note != "" {
				line += " · " + d.Catalog.Message(lang, "knowledge_draft_done", map[string]any{"note": note})
			}
			_, err := tx.ExecContext(ctx, `UPDATE knowledge_entries SET body = ?, updated_at = ?, version = version + 1 WHERE id = ?`,
				clip(body+"\n"+line, maxBody), now, id)
			return err
		}
		ids, err := incidentsOf(ctx, tx, id)
		if err != nil {
			return err
		}
		in, err := d.compose(ctx, tx, host, ids, lang)
		if err != nil {
			return err
		}
		if err := s.write(ctx, tx, id, in, ""); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE knowledge_entries SET updated_by = NULL, updated_at = ?, version = version + 1 WHERE id = ?`, now, id)
		return err
	})
	if err == nil && id != 0 && d.Changed != nil {
		d.Changed(id)
	}
	return err
}

func impactNames(ctx context.Context, tx *sql.Tx, id int64) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM incident_impacts WHERE incident_id = ? ORDER BY since, name`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// clip cuts s to at most n characters, ending with "…" when cut.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// WordTitles rewrites the titles of drafts that carry an object's coded name ("@linux_swap_used|web1",
// copied raw from the incident before titles were worded) so they read in the installation's
// language, as a new draft's does. Only drafts are touched: a confirmed entry may have been edited
// by a person. Run at start; with nothing left to word it changes nothing. It returns how many
// titles it rewrote.
func (d *Drafter) WordTitles(ctx context.Context) (int, error) {
	if d.Name == nil {
		return 0, nil
	}
	rows, err := d.Store.DB.Read().QueryContext(ctx, `SELECT e.id, e.title, i.root_name
		FROM knowledge_entries e
		JOIN knowledge_incidents ki ON ki.entry_id = e.id
		JOIN incidents i ON i.id = ki.incident_id
		WHERE e.status = 'draft' AND i.root_name LIKE '@%' ORDER BY e.id, i.id`)
	if err != nil {
		return 0, fmt.Errorf("knowledge: drafts with coded names: %w", err)
	}
	type fix struct {
		title string
		names []string
	}
	fixes := map[int64]*fix{}
	var order []int64
	for rows.Next() {
		var id int64
		var title, name string
		if err := rows.Scan(&id, &title, &name); err != nil {
			_ = rows.Close()
			return 0, err
		}
		if !strings.Contains(title, name) {
			continue
		}
		f := fixes[id]
		if f == nil {
			f = &fix{title: title}
			fixes[id] = f
			order = append(order, id)
		}
		f.names = append(f.names, name)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	_ = rows.Close()
	if len(order) == 0 {
		return 0, nil
	}
	lang := d.language(ctx)
	for _, id := range order {
		f := fixes[id]
		title := f.title
		for _, n := range f.names {
			title = strings.ReplaceAll(title, n, d.Name(lang, n))
		}
		title = clip(title, maxTitle)
		err := d.Store.DB.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE knowledge_entries SET title = ?, version = version + 1
				WHERE id = ? AND status = 'draft' AND title = ?`, title, id, f.title)
			return err
		})
		if err != nil {
			return 0, err
		}
	}
	return len(order), nil
}
