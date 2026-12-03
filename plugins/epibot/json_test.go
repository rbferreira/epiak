// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"
)

func TestTheObjectIsReadOutOfAModelsText(t *testing.T) {
	const object = `{"say":{"text":"ok"}}`
	for _, c := range []struct{ name, text string }{
		{"the object alone", object},
		{"a code fence around it", "```json\n" + object + "\n```"},
		{"words before it", "Here is the answer:\n" + object},
		{"words after it", object + "\nTell me if you need more."},
		{"a brace in the words after it", object + "\nThat is all } for now."},
		{"white space around it", "\n\t " + object + " \n"},
	} {
		got, err := objectIn(c.text)
		if err != nil || string(got) != object {
			t.Errorf("%s: %q, %v", c.name, got, err)
		}
	}
	const nested = `{"consult":{"tool":"list_incidents","args":{"host":"web1"}}}`
	if got, err := objectIn("Sure.\n" + nested + "\nDone."); err != nil || string(got) != nested {
		t.Errorf("a nested object: %q, %v", got, err)
	}
}

func TestAnAnswerThatIsNotOneObjectIsRefused(t *testing.T) {
	for _, c := range []struct{ name, text string }{
		{"no object", "I could not work out a next step."},
		{"an unfinished object", `{"say":{"text":"ok"`},
		{"not JSON", `{say: ok}`},
		{"an empty answer", ""},
	} {
		if _, err := objectIn(c.text); err == nil {
			t.Errorf("%s was read", c.name)
		}
	}
}

func TestAnAnswerOverTheSizeLimitIsNotRead(t *testing.T) {
	text := `{"say":{"text":"` + strings.Repeat("x", maxAnswer) + `"}}`
	if _, err := objectIn(text); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("%v", err)
	}
}

// A brace in the words before the reply, or an object that is not a reply, is not taken for it.
func TestTheReplyIsTheObjectThatHoldsOneOfItsKeys(t *testing.T) {
	const object = `{"say":{"text":"ok"}}`
	for _, c := range []struct{ name, text string }{
		{"a brace in the words before it", "The hosts {web1, nas2} are fine.\n" + object},
		{"an object that is no reply before it", `I looked at {"id":15}.` + "\n" + object},
		{"an empty object before it", "{} " + object},
	} {
		got, err := objectIn(c.text, "consult", "run", "propose", "say")
		if err != nil || string(got) != object {
			t.Errorf("%s: %q, %v", c.name, got, err)
		}
	}
	// With no reply among them, the first object comes back for the caller to refuse by name.
	if got, err := objectIn(`See {"id":15} and {"id":16}.`, "say"); err != nil || string(got) != `{"id":15}` {
		t.Errorf("no object holds a key: %q, %v", got, err)
	}
	// Many braces end the search: the answer is unreadable, not a long wait.
	if _, err := objectIn(strings.Repeat("{", 5000)+object, "say"); err == nil {
		t.Error("the reply was looked for past the limit of candidates")
	}
}
