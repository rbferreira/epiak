// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import "testing"

// The host's container engine and containers are its objects: a rename rekeys what the engine knows
// of them, so an open incident of one is not closed as removed and opened again.
func TestHostRenamedRekeysTheContainerObjects(t *testing.T) {
	e := newEnv(t, host("web1"))
	e.eng.mu.Lock()
	for _, k := range []string{"docker:web1", "container:web1/blog", "container:web10/blog"} {
		e.eng.state[k] = &objState{}
	}
	e.eng.mu.Unlock()
	e.eng.HostRenamed(ctx, "web1", "web2")
	e.eng.mu.Lock()
	defer e.eng.mu.Unlock()
	for _, k := range []string{"docker:web2", "container:web2/blog", "container:web10/blog"} {
		if e.eng.state[k] == nil {
			t.Errorf("%s is not known after the rename", k)
		}
	}
	for _, k := range []string{"docker:web1", "container:web1/blog"} {
		if e.eng.state[k] != nil {
			t.Errorf("%s is still known after the rename", k)
		}
	}
}
