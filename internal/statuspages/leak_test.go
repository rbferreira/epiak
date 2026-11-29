// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package statuspages

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestPublicShape: the JSON of a public page carries only the fields the spec lists.
func TestPublicShape(t *testing.T) {
	raw, _ := json.Marshal(Public{Entries: []PublicEntry{{Days: []*float64{}, Incidents: []PublicIncident{{Title: "x"}}}}})
	for _, forbidden := range []string{"host", "address", "label", "check", "reason", "root"} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("the public shape has a %q field: %s", forbidden, raw)
		}
	}
}
