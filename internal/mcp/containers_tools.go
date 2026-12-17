// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
)

// The containers tool (spec 081, FR-027). It calls GET /containers, the route the Containers screen
// reads, and hands back only what a model needs to answer "what is down": the host, the name, the
// image, the state, the health, the Compose project and the open incident. Labels, ports, ids,
// environment and the engine's own names never leave Epiak through here: the cut is made on a
// list of the fields that may, so a field added to the API later stays out until someone adds it.

// containerViews are the views of GET /containers.
var containerViews = []string{"attention", "running", "stopped", "all"}

// containerFields is what a container is reduced to.
type containerFields struct {
	Host           string `json:"host"`
	Name           string `json:"name"`
	Image          string `json:"image"`
	State          string `json:"state"`
	Health         string `json:"health,omitempty"`
	ComposeProject string `json:"compose_project,omitempty"`
	Expected       bool   `json:"expected"`
	Incident       *int64 `json:"incident,omitempty"`
}

// maxContainers is the most a call returns; the answer says when it left some out.
const maxContainers = 200

func listContainersTool() Tool {
	return Tool{Name: "list_containers", Method: "GET", Path: "/containers",
		Description: "The containers of the hosts running Docker or Podman: host, name, image, state (running, exited, restarting, gone...), health, Compose project and the open incident, if there is one. view is attention (an open incident, unhealthy, or down and not asked to stop; the default), running, stopped or all; host narrows to one host; q matches the name, image or Compose project. This is how they are now: one that died and came back, from lack of memory or in a loop of restarts, is in list_incidents, with its host and state all. Never labels, ports, ids or environment.",
		Args: []Arg{{Name: "view", Type: "string", Enum: containerViews, Description: "attention (default), running, stopped or all"},
			{Name: "host", Type: "string", Description: "a host's name"},
			{Name: "q", Type: "string", Description: "words to look for in the name, image or Compose project"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			view := str(a, "view")
			if view == "" {
				view = "attention"
			}
			if !slices.Contains(containerViews, view) {
				return nil, fmt.Errorf("view must be one of %v", containerViews)
			}
			q := values(a, "q")
			q.Set("view", view)
			host := str(a, "host")
			if host != "" && q.Get("q") == "" {
				q.Set("q", host) // the API matches the host's name too; the exact one is kept below
			}
			raw, err := c.get(ctx, "/containers", q)
			if err != nil {
				return nil, err
			}
			var all []containerFields
			if err := json.Unmarshal(raw, &all); err != nil {
				return nil, err
			}
			out := make([]containerFields, 0, len(all))
			for _, k := range all {
				if host == "" || k.Host == host {
					out = append(out, k)
				}
			}
			n := len(out)
			if n > maxContainers {
				out = out[:maxContainers]
			}
			return json.Marshal(map[string]any{"view": view, "count": n, "containers": out})
		}}
}
