// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package hostcmd

import (
	"errors"
	"strings"
)

// word is one word of a command after the shell's quote removal: exactly the text the program
// receives, except where glob or tilde say the shell would still expand it.
type word struct {
	text  string
	glob  bool // an unquoted *, ? or [: the shell expands it to file names
	tilde bool // an unquoted ~ at its start: the shell puts a home directory there
}

// redirect is one redirection of a simple command.
type redirect struct {
	op     string // ">" (also >> and >|: each writes target), "<" (reads target), "dup" (N>&M)
	target word
}

// simple is one simple command: its words and its redirections.
type simple struct {
	words     []word
	redirects []redirect
}

// text is the command as a person reads it, for the part of a verdict.
func (s simple) text() string {
	parts := make([]string, 0, len(s.words)+len(s.redirects))
	for _, w := range s.words {
		parts = append(parts, w.text)
	}
	for _, r := range s.redirects {
		switch r.op {
		case "dup":
			parts = append(parts, ">&"+r.target.text)
		default:
			parts = append(parts, r.op+" "+r.target.text)
		}
	}
	return strings.Join(parts, " ")
}

// errUnreadable is a line the lexer does not fully understand; such a line never runs.
var errUnreadable = errors.New("hostcmd: unreadable")

// unreadableErr says what the lexer refused, for the verdict's part.
type unreadableErr struct{ what string }

func (e *unreadableErr) Error() string { return "hostcmd: unreadable: " + e.what }
func (e *unreadableErr) Unwrap() error { return errUnreadable }

func refuse(what string) error { return &unreadableErr{what: what} }

// lex splits line into simple commands joined by |, ||, && and ;. It understands words, single and
// double quotes, backslash escapes and the plain redirections, and refuses everything that makes the
// shell compute text: $ outside single quotes, backticks, parentheses, braces, a lone &, here
// documents, process substitution, comments, newlines and control characters.
func lex(line string) ([]simple, error) {
	l := &lexer{src: line}
	return l.run()
}

type lexer struct {
	src  string
	i    int
	cmds []simple
	cur  simple
	// the word being read
	buf     strings.Builder
	inWord  bool
	glob    bool
	tilde   bool
	digits  bool // every character so far is an unquoted digit: a redirection's file descriptor
	pending string
}

func (l *lexer) run() ([]simple, error) {
	if strings.TrimSpace(l.src) == "" {
		return nil, refuse("an empty command")
	}
	for l.i < len(l.src) {
		c := l.src[l.i]
		switch {
		case c < 0x20 && c != '\t' || c == 0x7f:
			return nil, refuse("a newline or a control character")
		case c == ' ' || c == '\t':
			l.endWord()
			l.i++
		case c == '\'':
			l.startWord()
			end := strings.IndexByte(l.src[l.i+1:], '\'')
			if end < 0 {
				return nil, refuse("an unclosed quote")
			}
			if hasControl(l.src[l.i+1 : l.i+1+end]) {
				return nil, refuse("a newline or a control character")
			}
			l.buf.WriteString(l.src[l.i+1 : l.i+1+end])
			l.digits = false
			l.i += end + 2
		case c == '"':
			if err := l.double(); err != nil {
				return nil, err
			}
		case c == '\\':
			if l.i+1 >= len(l.src) {
				return nil, refuse("a backslash at the end")
			}
			if hasControl(l.src[l.i+1 : l.i+2]) {
				return nil, refuse("a newline or a control character")
			}
			l.startWord()
			l.buf.WriteByte(l.src[l.i+1])
			l.digits = false
			l.i += 2
		case c == '$':
			return nil, refuse("$, which the shell would replace")
		case c == '`':
			return nil, refuse("a backtick, which runs a command")
		case c == '(' || c == ')':
			return nil, refuse("parentheses")
		case c == '{' || c == '}':
			if l.src[l.i:] == "{}" || strings.HasPrefix(l.src[l.i:], "{} ") || strings.HasPrefix(l.src[l.i:], "{}\t") {
				if !l.inWord {
					// find's and xargs' placeholder, a word of its own.
					l.startWord()
					l.buf.WriteString("{}")
					l.digits = false
					l.i += 2
					continue
				}
			}
			return nil, refuse("braces")
		case c == '#' && !l.inWord:
			return nil, refuse("a comment")
		case c == ';':
			if strings.HasPrefix(l.src[l.i:], ";;") {
				return nil, refuse(";;")
			}
			if err := l.op(";"); err != nil {
				return nil, err
			}
			l.i++
		case c == '|':
			switch {
			case strings.HasPrefix(l.src[l.i:], "||"):
				if err := l.op("||"); err != nil {
					return nil, err
				}
				l.i += 2
			case strings.HasPrefix(l.src[l.i:], "|&"):
				return nil, refuse("|&")
			default:
				if err := l.op("|"); err != nil {
					return nil, err
				}
				l.i++
			}
		case c == '&':
			switch {
			case strings.HasPrefix(l.src[l.i:], "&&"):
				if err := l.op("&&"); err != nil {
					return nil, err
				}
				l.i += 2
			case strings.HasPrefix(l.src[l.i:], "&>"):
				// bash writes both outputs; dash runs the command in the background, then a bare
				// redirection (#698).
				return nil, refuse("&>, which bash and sh read differently")
			default:
				return nil, refuse("&, which runs a command in the background")
			}
		case c == '>' || c == '<':
			if err := l.redirection(); err != nil {
				return nil, err
			}
		default:
			l.startWord()
			if c == '*' || c == '?' || c == '[' {
				l.glob = true
			}
			if c == '~' && l.buf.Len() == 0 {
				l.tilde = true
			}
			if c < '0' || c > '9' {
				l.digits = false
			}
			l.buf.WriteByte(c)
			l.i++
		}
	}
	l.endWord()
	if len(l.cur.words) == 0 && len(l.cur.redirects) == 0 {
		// Only a trailing ; may leave an empty command.
		if l.pending != ";" {
			return nil, refuse("an operator without a command after it")
		}
	} else {
		l.cmds = append(l.cmds, l.cur)
	}
	return l.cmds, nil
}

func hasControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 && s[i] != '\t' || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func (l *lexer) startWord() {
	if !l.inWord {
		l.inWord, l.glob, l.tilde, l.digits = true, false, false, true
		l.buf.Reset()
	}
}

func (l *lexer) endWord() {
	if !l.inWord {
		return
	}
	l.cur.words = append(l.cur.words, word{text: l.buf.String(), glob: l.glob, tilde: l.tilde})
	l.inWord = false
	l.buf.Reset()
}

// op closes the current simple command at an operator.
func (l *lexer) op(o string) error {
	l.endWord()
	if len(l.cur.words) == 0 && len(l.cur.redirects) == 0 {
		return refuse("an operator without a command before it")
	}
	l.cmds = append(l.cmds, l.cur)
	l.cur = simple{}
	l.pending = o
	return nil
}

// double reads a double-quoted part: only \ before $ ` " \ escapes, and $ or ` refuse the line.
func (l *lexer) double() error {
	l.startWord()
	l.digits = false
	l.i++
	for l.i < len(l.src) {
		c := l.src[l.i]
		switch {
		case c == '"':
			l.i++
			return nil
		case c == '$' || c == '`':
			return refuse("$ or a backtick inside double quotes")
		case c < 0x20 && c != '\t' || c == 0x7f:
			return refuse("a newline or a control character")
		case c == '\\' && l.i+1 < len(l.src) && strings.IndexByte("$`\"\\", l.src[l.i+1]) >= 0:
			l.buf.WriteByte(l.src[l.i+1])
			l.i += 2
		default:
			l.buf.WriteByte(c)
			l.i++
		}
	}
	return refuse("an unclosed quote")
}

// redirection reads <, >, >>, >|, N>, N>>, N>&M, <&N and their target.
func (l *lexer) redirection() error {
	// One unquoted digit right before the operator is its file descriptor. A longer number is one
	// for bash and an argument for dash, /bin/sh on Debian: `date 12312359>/dev/null` (#697).
	if l.inWord {
		switch {
		case !l.digits:
			l.endWord()
		case l.buf.Len() > 1:
			return refuse("a number of more than one digit before a redirection")
		default:
			l.inWord = false
			l.buf.Reset()
		}
	}
	rest := l.src[l.i:]
	switch {
	case strings.HasPrefix(rest, "<<"), strings.HasPrefix(rest, "<>"), strings.HasPrefix(rest, "<("), strings.HasPrefix(rest, ">("):
		return refuse("a here document, <> or process substitution")
	case strings.HasPrefix(rest, "<&"), strings.HasPrefix(rest, ">&"):
		l.i += 2
		for l.i < len(l.src) && (l.src[l.i] == ' ' || l.src[l.i] == '\t') {
			l.i++
		}
		j := l.i
		for j < len(l.src) && l.src[j] >= '0' && l.src[j] <= '9' {
			j++
		}
		if j == l.i && j < len(l.src) && l.src[j] == '-' {
			j++
		}
		// A descriptor or - is the same in every sh. bash writes both outputs to a file named here
		// and moves a descriptor with N-, where dash refuses the line.
		if j == l.i || j < len(l.src) && strings.IndexByte(" \t;|&<>", l.src[j]) < 0 {
			return refuse(">& or <& with something other than a descriptor")
		}
		l.cur.redirects = append(l.cur.redirects, redirect{op: "dup", target: word{text: l.src[l.i:j]}})
		l.i = j
		return nil
	case strings.HasPrefix(rest, ">>"):
		l.i += 2
		return l.redirectTo(">")
	case strings.HasPrefix(rest, ">|"):
		l.i += 2
		return l.redirectTo(">")
	case rest[0] == '>':
		l.i++
		return l.redirectTo(">")
	default:
		l.i++
		return l.redirectTo("<")
	}
}

// redirectTo reads the target word of a redirection.
func (l *lexer) redirectTo(op string) error {
	for l.i < len(l.src) && (l.src[l.i] == ' ' || l.src[l.i] == '\t') {
		l.i++
	}
	if l.i >= len(l.src) || strings.IndexByte(";|&<>", l.src[l.i]) >= 0 {
		return refuse("a redirection without a file")
	}
	// Read one word with the same rules, into a separate simple command, then take it back.
	saved := l.cur
	l.cur = simple{}
	for l.i < len(l.src) {
		c := l.src[l.i]
		if c == ' ' || c == '\t' || strings.IndexByte(";|&<>", c) >= 0 {
			break
		}
		switch {
		case c == '\'':
			l.startWord()
			end := strings.IndexByte(l.src[l.i+1:], '\'')
			if end < 0 {
				return refuse("an unclosed quote")
			}
			if hasControl(l.src[l.i+1 : l.i+1+end]) {
				return refuse("a newline or a control character")
			}
			l.buf.WriteString(l.src[l.i+1 : l.i+1+end])
			l.i += end + 2
		case c == '"':
			if err := l.double(); err != nil {
				return err
			}
		case c == '\\':
			if l.i+1 >= len(l.src) {
				return refuse("a backslash at the end")
			}
			// A backslash and a newline join two lines for sh: the file would be another (#367).
			if hasControl(l.src[l.i+1 : l.i+2]) {
				return refuse("a newline or a control character")
			}
			l.startWord()
			l.buf.WriteByte(l.src[l.i+1])
			l.i += 2
		case c == '$' || c == '`' || c == '(' || c == ')' || c == '{' || c == '}':
			return refuse("a redirection's file the shell would compute")
		case c < 0x20 || c == 0x7f:
			return refuse("a newline or a control character")
		default:
			l.startWord()
			if c == '*' || c == '?' || c == '[' {
				l.glob = true
			}
			if c == '~' && l.buf.Len() == 0 {
				l.tilde = true
			}
			l.buf.WriteByte(c)
			l.i++
		}
	}
	l.endWord()
	target := l.cur.words
	l.cur = saved
	if len(target) != 1 {
		return refuse("a redirection without a file")
	}
	l.cur.redirects = append(l.cur.redirects, redirect{op: op, target: target[0]})
	return nil
}
