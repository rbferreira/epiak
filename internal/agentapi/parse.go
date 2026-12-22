// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// What ParseOut refuses. A caller tests one with errors.Is.
var (
	ErrTooLarge       = errors.New("agentapi: the answer is over the size limit")
	ErrNotJSON        = errors.New("agentapi: the answer is not one JSON object")
	ErrUnknownField   = errors.New("agentapi: unknown field")
	ErrNoAnswer       = errors.New("agentapi: the answer holds no kind of answer")
	ErrSeveralAnswers = errors.New("agentapi: the answer holds more than one kind")
	ErrEmpty          = errors.New("agentapi: a required text is empty")
	ErrTooLong        = errors.New("agentapi: a text is over its limit")
	ErrTooMany        = errors.New("agentapi: too many facts or commands")
	ErrBadCommand     = errors.New("agentapi: a command must be one line with no NUL")
	ErrBadOp          = errors.New("agentapi: an operation is none of add, join, correct, archive")
)

// Refused says whether err is one of ParseOut's refusals: the plugin answered, and what it answered
// cannot be used.
func Refused(err error) bool {
	for _, e := range []error{ErrTooLarge, ErrNotJSON, ErrUnknownField, ErrNoAnswer, ErrSeveralAnswers, ErrEmpty, ErrTooLong, ErrTooMany, ErrBadCommand, ErrBadOp} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// ParseOut reads a plugin's answer: one JSON object of at most MaxOutBytes, holding exactly one
// kind of answer and no field Epiak does not know. Every text loses its surrounding white space
// and is held to its limit. A command or a tool name is read, never interpreted: what it means,
// and whether this person may have it, is judged elsewhere.
func ParseOut(raw []byte) (Out, error) {
	if len(raw) > MaxOutBytes {
		return Out{}, ErrTooLarge
	}
	body := bytes.TrimSpace(raw)
	if len(body) == 0 || body[0] != '{' {
		return Out{}, ErrNotJSON
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	var out Out
	if err := dec.Decode(&out); err != nil {
		return Out{}, decodeErr(err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Out{}, ErrNotJSON
	}
	set := 0
	for _, one := range []bool{out.AskModel != nil, out.Say != nil, out.Consult != nil, out.Run != nil, out.Propose != nil, out.End != nil, out.Study != nil} {
		if one {
			set++
		}
	}
	if set == 0 {
		return Out{}, ErrNoAnswer
	}
	if set > 1 {
		return Out{}, ErrSeveralAnswers
	}
	var err error
	switch {
	case out.AskModel != nil:
		err = out.AskModel.clean()
	case out.Say != nil:
		err = out.Say.clean()
	case out.Consult != nil:
		err = out.Consult.clean()
	case out.Run != nil:
		err = out.Run.clean()
	case out.Propose != nil:
		err = out.Propose.clean()
	case out.End != nil:
		err = out.End.clean()
	case out.Study != nil:
		err = out.Study.clean()
	}
	if err != nil {
		return Out{}, err
	}
	return out, nil
}

// decodeErr tells a field Epiak does not know from a document that is not the object the contract
// describes.
func decodeErr(err error) error {
	if strings.Contains(err.Error(), "unknown field") {
		return ErrUnknownField
	}
	return ErrNotJSON
}

// clipText trims s and refuses it when it is over max bytes.
func clipText(s string, max int) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > max {
		return "", ErrTooLong
	}
	return s, nil
}

// cleanCommand reads one command: a single line of at most MaxCommandLen bytes, with no NUL. What
// it would do on the host is not asked here.
func cleanCommand(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ErrEmpty
	}
	if len(s) > MaxCommandLen {
		return "", ErrTooLong
	}
	if strings.ContainsAny(s, "\n\r\x00") {
		return "", ErrBadCommand
	}
	return s, nil
}

func (a *AskModel) clean() error {
	var err error
	if a.System, err = clipText(a.System, MaxModelPrompt); err != nil {
		return err
	}
	if a.User, err = clipText(a.User, MaxModelPrompt); err != nil {
		return err
	}
	if a.User == "" {
		return ErrEmpty
	}
	return nil
}

func (s *Say) clean() error {
	var err error
	if s.Text, err = clipText(s.Text, MaxSayText); err != nil {
		return err
	}
	if s.Conclusion, err = clipText(s.Conclusion, MaxConclusion); err != nil {
		return err
	}
	if s.CheckFirst, err = clipText(s.CheckFirst, MaxCheckFirst); err != nil {
		return err
	}
	if s.Text == "" && s.Conclusion == "" {
		return ErrEmpty
	}
	if len(s.Facts) > MaxFacts || len(s.Evidence) > MaxEvidence {
		return ErrTooMany
	}
	for i := range s.Facts {
		f := &s.Facts[i]
		// A ref Epiak never gave is dropped where the answer is drawn, not refused here.
		f.Ref = strings.TrimSpace(f.Ref)
		if f.Text, err = clipText(f.Text, MaxFactText); err != nil {
			return err
		}
		if f.Text == "" {
			return ErrEmpty
		}
	}
	if s.Asks != nil {
		return s.Asks.clean()
	}
	return nil
}

// clean holds a question to its limits: a question, and one to MaxChoices choices of one line each.
func (a *Asks) clean() error {
	var err error
	if a.Question, err = clipText(a.Question, MaxReason); err != nil {
		return err
	}
	if a.Question == "" || len(a.Choices) == 0 {
		return ErrEmpty
	}
	if len(a.Choices) > MaxChoices {
		return ErrTooMany
	}
	for i := range a.Choices {
		if a.Choices[i], err = clipText(a.Choices[i], MaxChoiceLen); err != nil {
			return err
		}
		if a.Choices[i] == "" {
			return ErrEmpty
		}
		if strings.ContainsAny(a.Choices[i], "\n\r") {
			return ErrBadCommand
		}
	}
	return nil
}

func (c *Consult) clean() error {
	c.Tool = strings.TrimSpace(c.Tool)
	if c.Tool == "" {
		return ErrEmpty
	}
	if len(c.Args) > MaxConsultArgs {
		return ErrTooLong
	}
	return nil
}

func (r *Run) clean() error {
	var err error
	r.Host = strings.TrimSpace(r.Host)
	if r.Host == "" {
		return ErrEmpty
	}
	if r.Command, err = cleanCommand(r.Command); err != nil {
		return err
	}
	if r.Reason, err = clipText(r.Reason, MaxReason); err != nil {
		return err
	}
	return nil
}

func (p *Propose) clean() error {
	var err error
	p.Host = strings.TrimSpace(p.Host)
	if p.Host == "" {
		return ErrEmpty
	}
	if p.Problem, err = clipText(p.Problem, MaxReason); err != nil {
		return err
	}
	if len(p.Commands) == 0 {
		return ErrEmpty
	}
	if len(p.Commands) > MaxCommandsInProposal || len(p.Evidence) > MaxEvidence {
		return ErrTooMany
	}
	for i := range p.Commands {
		c := &p.Commands[i]
		if c.Command, err = cleanCommand(c.Command); err != nil {
			return err
		}
		if c.What, err = clipText(c.What, MaxReason); err != nil {
			return err
		}
	}
	if p.Expect, err = clipText(p.Expect, MaxReason); err != nil {
		return err
	}
	if p.Risk, err = clipText(p.Risk, MaxReason); err != nil {
		return err
	}
	return nil
}

// clean holds a study answer to its limits. Whether a note, a subject or a source exists, and what a
// text says, is the notebook's to judge, one operation at a time. What is only too long is cut, and
// the operation judged as it stands: the model cannot be asked again, and one over-long list is no
// reason to lose the other operations of its group.
func (s *StudyOut) clean() error {
	if len(s.Ops) > MaxStudyOps {
		return ErrTooMany
	}
	for i := range s.Ops {
		op := &s.Ops[i]
		switch op.Do {
		case "add", "join", "correct", "archive":
		default:
			return ErrBadOp
		}
		op.Notes = op.Notes[:min(len(op.Notes), MaxNoteIDs)]
		op.Sources = op.Sources[:min(len(op.Sources), MaxOpSources)]
		var err error
		if op.Text, err = clipText(op.Text, MaxNoteText); err != nil {
			return err
		}
		words := []*string{&op.Subject, &op.Kind}
		for j := range op.Sources {
			words = append(words, &op.Sources[j].Kind, &op.Sources[j].Ref, &op.Sources[j].Day)
		}
		for _, w := range words {
			*w, _ = Cut(strings.TrimSpace(*w), MaxNoteWord)
		}
	}
	return nil
}

func (e *End) clean() error {
	var err error
	if e.Reason, err = clipText(e.Reason, MaxReason); err != nil {
		return err
	}
	return nil
}
