// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentloop

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxOpenRows is the most open incidents listed in a step's context; the rest are counted.
const MaxOpenRows = 20

const maxOpenTitle = 160

// OpenRow is one open incident as the step's context lists it.
type OpenRow struct {
	ID       int64
	Severity string
	Title    string
	Since    string
	By       string
}

var lineBreakReplacer = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

func cleanOpenTitle(s string) string {
	s = strings.TrimSpace(lineBreakReplacer.Replace(s))
	if utf8.RuneCountInString(s) <= maxOpenTitle {
		return s
	}
	return string([]rune(s)[:maxOpenTitle])
}

// OpenBlock builds the context block of incidents open right now: at most MaxOpenRows lines, each
// title on one line and cut at 160 characters (runes).
func OpenBlock(rows []OpenRow, more int) string {
	if len(rows) == 0 {
		return "# Open right now\n\nNo incident is open right now."
	}
	if len(rows) > MaxOpenRows {
		more += len(rows) - MaxOpenRows
		rows = rows[:MaxOpenRows]
	}
	var w strings.Builder
	w.WriteString("# Open right now\n\nIncidents open at this moment, most severe first. They are on the person's overview: never answer as if they were not there.\n")
	for i, r := range rows {
		if i > 0 {
			w.WriteByte('\n')
		}
		fmt.Fprintf(&w, "- incident %d · %s · since %s · %s", r.ID, r.Severity, r.Since, cleanOpenTitle(r.Title))
		if r.By != "" {
			fmt.Fprintf(&w, " · seen or taken by %s", r.By)
		}
	}
	if more > 0 {
		fmt.Fprintf(&w, "\n- and %d more: list_incidents shows all", more)
	}
	return w.String()
}

// open adds to the step's context what is open right now, as the person's screens show it. It goes
// in Context for the same reasons as notes: every plugin reads Context, and Marshal fences it as
// data.
func (st *stepper) open(ctx context.Context) {
	if st.s.Open == nil {
		return
	}
	block, err := st.s.Open(ctx, st.p)
	if err != nil {
		st.s.logf("the open incidents could not be read for a step", "conversation", st.id, "err", err)
		return
	}
	if block == "" {
		return
	}
	if st.incident != "" {
		st.incident += "\n\n"
	}
	st.incident += block
}
