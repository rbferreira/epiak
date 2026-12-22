// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/untrusted"
)

// The material of a study goes fenced as data; the guidance, the administrator's words, does not;
// and the caller's turn is left as it was.
func TestMarshalFencesTheMaterial(t *testing.T) {
	in := In{V: Version, Place: PlaceStudy, Lang: LangEN, Study: &Study{Kind: "night", Material: `{"hosts":[{"name":"web1"}]}`,
		Guidance: "Leave the lab hosts out.", MaxOps: MaxStudyOps, MaxPerSubject: 10, MaxText: 300}}
	b, err := in.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	var got In
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	m := got.Study.Material
	if !strings.HasPrefix(m, untrusted.Open) || !strings.HasSuffix(m, untrusted.Close) || !strings.Contains(m, `"name":"web1"`) {
		t.Errorf("the material: %q", m)
	}
	if got.Study.Guidance != "Leave the lab hosts out." || got.Study.MaxOps != 40 || got.Study.Kind != "night" {
		t.Errorf("the study: %+v", got.Study)
	}
	if in.Study.Material != `{"hosts":[{"name":"web1"}]}` {
		t.Errorf("Marshal changed the caller's study: %q", in.Study.Material)
	}
}

func ops(n int) string {
	var w strings.Builder
	for i := range n {
		if i > 0 {
			w.WriteString(",")
		}
		fmt.Fprintf(&w, `{"do":"archive","note":%d}`, i+1)
	}
	return w.String()
}

// A study answer is one kind of answer like the others, held to its limits; no prose rides with it.
func TestParseStudy(t *testing.T) {
	good := `{"study":{"ops":[{"do":"add","subject":" host:web1 ","kind":"pattern","text":"  fails on Sundays  ","every_s":604800,
		"sources":[{"kind":"incident","ref":"12","day":"2026-12-06"}]},{"do":"join","note":3,"notes":[4,5],"text":"t","sources":[]}]}}`
	out, err := ParseOut([]byte(good))
	if err != nil || out.Study == nil || len(out.Study.Ops) != 2 {
		t.Fatalf("%+v %v", out, err)
	}
	if op := out.Study.Ops[0]; op.Subject != "host:web1" || op.Text != "fails on Sundays" || op.EveryS != 604800 || op.Sources[0].Ref != "12" {
		t.Errorf("the first operation: %+v", op)
	}
	if out, err := ParseOut([]byte(`{"study":{"ops":[]}}`)); err != nil || out.Study == nil || len(out.Study.Ops) != 0 {
		t.Errorf("nothing to learn: %+v %v", out, err)
	}
	for name, c := range map[string]struct {
		raw  string
		want error
	}{
		"41 operations":         {`{"study":{"ops":[` + ops(41) + `]}}`, ErrTooMany},
		"prose beside it":       {`{"study":{"ops":[],"text":"I learned a lot"}}`, ErrUnknownField},
		"prose instead":         {`Tonight nothing new happened.`, ErrNotJSON},
		"an unknown operation":  {`{"study":{"ops":[{"do":"delete","note":1}]}}`, ErrBadOp},
		"an operation's prose":  {`{"study":{"ops":[{"do":"add","why":"because"}]}}`, ErrUnknownField},
		"with a say":            {`{"study":{"ops":[]},"say":{"text":"hi"}}`, ErrSeveralAnswers},
		"a text over the limit": {`{"study":{"ops":[{"do":"add","text":"` + strings.Repeat("a", MaxNoteText+1) + `"}]}}`, ErrTooLong},
	} {
		_, err := ParseOut([]byte(c.raw))
		if !errors.Is(err, c.want) || !Refused(err) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	// A list or a word over its limit is cut, not the whole answer refused: the operations beside it stay.
	long := `{"do":"add","subject":"` + strings.Repeat("é", MaxNoteWord) + `","sources":[` + strings.Repeat(`{"kind":"a","ref":"b","day":"c"},`, MaxOpSources) + `{"kind":"a","ref":"` + strings.Repeat("é", MaxNoteWord) + `","day":"c"}]}`
	out, err = ParseOut([]byte(`{"study":{"ops":[` + long + `,{"do":"join","note":1,"notes":[` + strings.Repeat("2,", MaxNoteIDs) + `3],"text":"t","sources":[]}]}}`))
	if err != nil || len(out.Study.Ops) != 2 {
		t.Fatalf("33 sources, 11 notes, long words: %+v %v", out, err)
	}
	if op := out.Study.Ops[0]; len(op.Sources) != MaxOpSources || len(op.Subject) > MaxNoteWord || !utf8.ValidString(op.Subject) {
		t.Errorf("sources %d, subject %d bytes, valid %v", len(op.Sources), len(op.Subject), utf8.ValidString(op.Subject))
	}
	if op := out.Study.Ops[1]; len(op.Notes) != MaxNoteIDs {
		t.Errorf("a join of %d notes", len(op.Notes))
	}
	if Refused(errors.New("the module trapped")) {
		t.Error("an error of the module is not a refusal of its answer")
	}
	if _, err := ParseOut([]byte(`{"study":{"ops":[` + ops(MaxStudyOps) + `]}}`)); err != nil {
		t.Errorf("40 operations: %v", err)
	}
}
