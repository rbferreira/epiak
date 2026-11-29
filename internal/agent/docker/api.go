// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package docker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// The projections below decode only the fields the agent uses: encoding/json skips every other
// field, so Config.Env, mounts, State.Error (free text) and the rest never reach a Go value.

// Label keys read for a container's identity only; never sent.
const (
	// A Swarm task container carries these (moby daemon/cluster/executor/container). There is no
	// slot label: the slot is in the task name, "<service>.<slot>.<task id>".
	labelSwarmService  = "com.docker.swarm.service.name"
	labelSwarmTaskName = "com.docker.swarm.task.name"
	labelSwarmTaskID   = "com.docker.swarm.task.id"
)

// labels keeps, of a container's labels, only agentproto.ContainerLabels and the identity keys
// above. The rest are dropped while decoding.
type labels map[string]string

func (l *labels) UnmarshalJSON(b []byte) error {
	var all map[string]string
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	out := labels{}
	for k, v := range all {
		if slices.Contains(agentproto.ContainerLabels, k) || k == labelSwarmService || k == labelSwarmTaskName || k == labelSwarmTaskID {
			out[k] = v
		}
	}
	*l = out
	return nil
}

// summary is one entry of GET /containers/json?all=1.
type summary struct {
	ID      string   `json:"Id"`
	Names   []string `json:"Names"`
	Image   string   `json:"Image"`
	ImageID string   `json:"ImageID"`
	Created int64    `json:"Created"`
	State   string   `json:"State"`
	Status  string   `json:"Status"` // "Up 2 hours (healthy)": only its health hint is read
	Labels  labels   `json:"Labels"`
	Ports   []struct {
		IP          string `json:"IP"`
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
}

// name is the engine's name without its leading slash.
func (s summary) name() string {
	if len(s.Names) == 0 {
		return ""
	}
	return strings.TrimPrefix(s.Names[0], "/")
}

// healthHint is the health the Status text shows, to notice a change without an inspect.
func (s summary) healthHint() string {
	switch {
	case strings.Contains(s.Status, "(healthy)"):
		return "healthy"
	case strings.Contains(s.Status, "(unhealthy)"):
		return "unhealthy"
	case strings.Contains(s.Status, "(health: starting)"):
		return "starting"
	}
	return ""
}

// inspect is the projection of GET /containers/{id}/json.
type inspect struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	Image string `json:"Image"` // the image id
	State struct {
		Status     string    `json:"Status"`
		Pid        int       `json:"Pid"`
		ExitCode   int       `json:"ExitCode"`
		OOMKilled  bool      `json:"OOMKilled"`
		StartedAt  time.Time `json:"StartedAt"`
		FinishedAt time.Time `json:"FinishedAt"`
		Health     *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	RestartCount int `json:"RestartCount"`
	HostConfig   struct {
		NetworkMode   string `json:"NetworkMode"`
		RestartPolicy struct {
			Name string `json:"Name"`
		} `json:"RestartPolicy"`
	} `json:"HostConfig"`
	Config struct {
		Image string `json:"Image"`
	} `json:"Config"`
}

// health is the healthcheck's verdict, "" without a healthcheck.
func (i inspect) health() string {
	if i.State.Health == nil || i.State.Health.Status == "none" {
		return ""
	}
	return i.State.Health.Status
}

// event is one container event. Its attributes carry every label of the container: only the
// name is kept (the exit code comes from the inspect).
type event struct {
	Type   string `json:"Type"`
	Action string `json:"Action"`
	Actor  struct {
		ID         string     `json:"ID"`
		Attributes attributes `json:"Attributes"`
	} `json:"Actor"`
	TimeNano int64 `json:"timeNano"`
}

type attributes struct {
	Name     string
	ExitCode string // of a die: "137"; Podman writes it as exitCode and containerExitCode
}

func (a *attributes) UnmarshalJSON(b []byte) error {
	var all map[string]string
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	*a = attributes{Name: all["name"], ExitCode: cmp.Or(all["exitCode"], all["containerExitCode"])}
	return nil
}

// kind is the action without the detail some carry ("health_status: healthy").
func (e event) kind() string {
	k, _, _ := strings.Cut(e.Action, ":")
	return strings.TrimSpace(k)
}

// eventFilter asks for the container actions the agent reads: how containers start and end, and
// health changes (which say an inspect is due).
var eventFilter = func() string {
	b, _ := json.Marshal(map[string][]string{"type": {"container"},
		"event": {"start", "die", "kill", "stop", "restart", "oom", "health_status"}})
	return string(b)
}()

// list reads every container.
func (c *client) list(ctx context.Context) ([]summary, error) {
	var out []summary
	err := c.get(ctx, "/containers/json", url.Values{"all": {"1"}}, listAnswer, &out)
	return out, err
}

// inspectOne reads one container. A container removed meanwhile is errGone.
func (c *client) inspectOne(ctx context.Context, id string) (inspect, error) {
	var out inspect
	err := c.get(ctx, "/containers/"+id+"/json", nil, inspectAnswer, &out)
	return out, err
}

// libpodInspect is the projection of Podman's GET /libpod/containers/{id}/json: one flag.
type libpodInspect struct {
	State struct {
		StoppedByUser bool `json:"StoppedByUser"`
	} `json:"State"`
}

// stoppedByUser reads whether Podman records that a person stopped or killed the container
// (podman stop, kill, systemctl stop of its unit). Podman's Docker-compatible events carry no
// stop, and its compatible inspect no such flag.
func (c *client) stoppedByUser(ctx context.Context, id string) (bool, error) {
	var out libpodInspect
	err := c.get(ctx, "/v"+libpodAPI+"/libpod/containers/"+id+"/json", nil, inspectAnswer, &out)
	return out.State.StoppedByUser, err
}

// events reads the container events between since and until, oldest first. With until set the
// engine answers what it kept and ends the answer instead of streaming.
func (c *client) events(ctx context.Context, since, until time.Time) ([]event, error) {
	q := url.Values{"since": {unixNano(since)}, "until": {unixNano(until)}, "filters": {eventFilter}}
	body, err := c.open(ctx, "/events", q, eventsAnswer)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	dec := json.NewDecoder(body)
	var out []event
	for {
		var e event
		if err := dec.Decode(&e); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("docker: events: %w", err)
		}
		if e.Type == "" || e.Type == "container" {
			out = append(out, e)
		}
	}
	slices.SortStableFunc(out, func(a, b event) int {
		switch {
		case a.TimeNano < b.TimeNano:
			return -1
		case a.TimeNano > b.TimeNano:
			return 1
		}
		return 0
	})
	return out, nil
}

// unixNano is the engine's "seconds.nanoseconds" form of a time.
func unixNano(t time.Time) string {
	return fmt.Sprintf("%d.%09d", t.Unix(), t.Nanosecond())
}
