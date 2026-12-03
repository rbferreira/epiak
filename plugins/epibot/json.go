// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"strings"
)

// maxAnswer is the most of a model's answer the plugin reads: a reply is one small object, and a
// text larger than this is not one.
const maxAnswer = 64 << 10

// errUnreadable is a model answer that is not one JSON object.
var errUnreadable = errors.New("the answer is not one JSON object")

// strSchema is the schema of a string field.
var strSchema = map[string]any{"type": "string"}

// maxCandidates is how many "{" of an answer are tried as the start of the reply.
const maxCandidates = 64

// objectIn reads the reply out of a model's answer: text before or after it and a code fence around
// it are ignored. The reply is the first JSON object that holds one of keys (any object when no key
// is given), so a brace in the words before it, or an example the model repeated, is not taken for
// it; it ends where the decoder says it ends, so a brace in the words after it cannot swallow it.
// When no object holds a key, the first object there is comes back, for the caller to say what is
// wrong with it.
func objectIn(text string, keys ...string) ([]byte, error) {
	if len(text) > maxAnswer {
		return nil, errors.New("the answer is over the size limit")
	}
	var first []byte
	from := 0
	for range maxCandidates {
		i := strings.Index(text[from:], "{")
		if i < 0 {
			break
		}
		start := from + i
		body := text[start:]
		dec := json.NewDecoder(strings.NewReader(body))
		var obj map[string]json.RawMessage
		if err := dec.Decode(&obj); err == nil {
			if holdsOne(obj, keys) {
				return []byte(body[:dec.InputOffset()]), nil
			}
			if first == nil {
				first = []byte(body[:dec.InputOffset()])
			}
		}
		from = start + 1
	}
	if first != nil {
		return first, nil
	}
	return nil, errUnreadable
}

func holdsOne(obj map[string]json.RawMessage, keys []string) bool {
	if len(keys) == 0 {
		return true
	}
	for _, k := range keys {
		if _, ok := obj[k]; ok {
			return true
		}
	}
	return false
}

// schemaOf marshals a schema built of maps, strings and slices, which always marshals.
func schemaOf(v map[string]any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
