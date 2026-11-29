// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// The rule of a label (spec 021): a key of letters, digits and _, not starting with a digit or
// with __, and not one Epiak sets itself; a value of any text. The UI states the same rule in its
// hint (web/app/src/forms/labels.ts) and the catalog messages repeat it.
var labelKeyPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// reservedLabels are set by Epiak on check series.
var reservedLabels = map[string]bool{"host": true, "check": true, "type": true, "state": true, "maintenance": true}

// ValidLabelKey returns "" when name may be a label's key, else the catalog code that says why.
func ValidLabelKey(name string) string {
	switch {
	case !labelKeyPattern.MatchString(name) || strings.HasPrefix(name, "__"):
		return "invalid_label_name"
	case reservedLabels[name]:
		return "reserved_label"
	}
	return ""
}

// maxLabelValue bounds the value of a colour's pair, so a row stays a row.
const maxLabelValue = 256

// LabelColorNames is the palette of quick choices: names the UI draws from theme tokens
// (DESIGN.md §4, "Label tags"); green and gold are left out because up is green and medium and
// high are amber. Any other colour is a hexadecimal #rrggbb (issue #190): the colour is a 7 px
// square beside the words, so it never carries the text's contrast.
var LabelColorNames = []string{"blue", "cyan", "teal", "indigo", "violet", "plum", "magenta", "mauve", "brown", "slate"}

// hexColor is a colour of the picker: #rrggbb.
var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// LabelColor is the colour of one key=value.
type LabelColor struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Color string `json:"color"`
}

// LabelPair is a key=value in use, and how many hosts carry it.
type LabelPair struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Count int    `json:"count"`
	Color string `json:"color"`
}

// ValidateLabelColor checks one colour assignment; an empty colour is valid (it clears).
func ValidateLabelColor(c LabelColor) error {
	if code := ValidLabelKey(c.Key); code != "" {
		return &FieldError{Field: "key", Code: code, Params: map[string]any{"name": c.Key}}
	}
	if strings.TrimSpace(c.Value) == "" || utf8.RuneCountInString(c.Value) > maxLabelValue {
		return &FieldError{Field: "value", Code: "invalid_label_value", Params: map[string]any{"max": maxLabelValue}}
	}
	if c.Color != "" && !slices.Contains(LabelColorNames, c.Color) && !hexColor.MatchString(c.Color) {
		return &FieldError{Field: "color", Code: "invalid_label_color", Params: map[string]any{"allowed": strings.Join(LabelColorNames, ", ")}}
	}
	return nil
}

// LabelColors lists the colours, ordered by key then value.
func (s *Store) LabelColors(ctx context.Context) ([]LabelColor, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT key, value, color FROM label_colors ORDER BY key, value`)
	if err != nil {
		return nil, fmt.Errorf("inventory: label colors: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []LabelColor{}
	for rows.Next() {
		var c LabelColor
		if err := rows.Scan(&c.Key, &c.Value, &c.Color); err != nil {
			return nil, fmt.Errorf("inventory: label colors: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetLabelColor sets the colour of a pair; an empty colour removes it.
func (s *Store) SetLabelColor(ctx context.Context, c LabelColor) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error { return s.SetLabelColorTx(ctx, tx, c) })
}

// SetLabelColorTx is SetLabelColor inside the caller's transaction (an import).
func (s *Store) SetLabelColorTx(ctx context.Context, tx *sql.Tx, c LabelColor) error {
	if err := ValidateLabelColor(c); err != nil {
		return err
	}
	var err error
	if c.Color == "" {
		_, err = tx.ExecContext(ctx, `DELETE FROM label_colors WHERE key = ? AND value = ?`, c.Key, c.Value)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO label_colors (key, value, color) VALUES (?, ?, ?)
			ON CONFLICT (key, value) DO UPDATE SET color = excluded.color`, c.Key, c.Value, c.Color)
	}
	if err != nil {
		return fmt.Errorf("inventory: set label color: %w", err)
	}
	return nil
}

// LabelPairs lists every key=value on a host, with how many hosts carry it, and its colour;
// a coloured pair nothing carries any more is listed with a count of zero. Ordered by key, value.
func (s *Store) LabelPairs(ctx context.Context) ([]LabelPair, error) {
	counts := map[[2]string]int{}
	rows, err := s.db.Read().QueryContext(ctx, `SELECT labels FROM hosts`)
	if err != nil {
		return nil, fmt.Errorf("inventory: label pairs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("inventory: label pairs: %w", err)
		}
		var labels map[string]string
		if json.Unmarshal([]byte(raw), &labels) != nil {
			continue // a malformed row is the store's to report, not this list's
		}
		for k, v := range labels {
			counts[[2]string{k, v}]++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("inventory: label pairs: %w", err)
	}
	colors, err := s.LabelColors(ctx)
	if err != nil {
		return nil, err
	}
	colorOf := map[[2]string]string{}
	for _, c := range colors {
		k := [2]string{c.Key, c.Value}
		colorOf[k] = c.Color
		if _, ok := counts[k]; !ok {
			counts[k] = 0
		}
	}
	out := make([]LabelPair, 0, len(counts))
	for k, n := range counts {
		out = append(out, LabelPair{Key: k[0], Value: k[1], Count: n, Color: colorOf[k]})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].Value < out[j].Value
	})
	return out, nil
}
