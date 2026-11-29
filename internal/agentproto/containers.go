// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

import "time"

// ContainerReportVersion is the version of ContainerReport this build writes. A server reads the
// versions it knows and ignores a report of a later one; a server from before spec 081 ignores
// Results.Containers altogether, as JSON decoding drops unknown fields.
const ContainerReportVersion = 1

// MaxContainers is how many containers an agent reports per host, in the list and as series
// (spec 081, FR-012). The rest are counted in ContainerReport.Omitted.
const MaxContainers = 150

// Engines in ContainerReport.Engine.
const (
	EngineDocker = "docker"
	EnginePodman = "podman"
)

// ContainerReport is the complete list of a host's containers, as the agent last read it from the
// container engine (spec 081). It is sent when it changes and after every connection; a round in
// which the engine could not be read sends nothing, so the server keeps the last list and learns
// the engine is unreachable from the epiak_docker_up series.
type ContainerReport struct {
	Version       int         `json:"v"`
	Engine        string      `json:"engine"`
	EngineVersion string      `json:"engine_version,omitempty"`
	At            time.Time   `json:"at"`
	CgroupV2      bool        `json:"cgroup_v2"` // false: no usage series (cgroup v1, or not readable)
	Containers    []Container `json:"containers"`
	Omitted       int         `json:"omitted,omitempty"` // containers past MaxContainers, not listed
}

// Container is one container. Name is how Epiak knows it from one recreation to the next, and the
// value of the container label on its series; the engine's id is kept only for reference.
// Environment variables, mounts and labels outside an allow-list are never read into it.
type Container struct {
	Name          string            `json:"name"`
	EngineName    string            `json:"engine_name,omitempty"` // the engine's name, when Name differs
	ID            string            `json:"id"`
	Image         string            `json:"image"`    // the reference it was created from, as given
	ImageID       string            `json:"image_id"` // the image's digest
	State         string            `json:"state"`    // created, running, paused, restarting, removing, exited, dead
	Health        string            `json:"health,omitempty"`
	Created       time.Time         `json:"created"`
	StartedAt     *time.Time        `json:"started_at,omitempty"`
	FinishedAt    *time.Time        `json:"finished_at,omitempty"`
	RestartCount  int               `json:"restart_count"`
	RestartPolicy string            `json:"restart_policy,omitempty"`
	NetworkMode   string            `json:"network_mode,omitempty"`
	ExitCode      *int              `json:"exit_code,omitempty"`      // while not running
	ExitRequested *bool             `json:"exit_requested,omitempty"` // only when the agent saw how it exited
	OOMKilled     bool              `json:"oom_killed,omitempty"`
	Ports         []ContainerPort   `json:"ports,omitempty"`
	Labels        map[string]string `json:"labels,omitempty"` // ContainerLabels only
}

// ContainerPort is one published or exposed port.
type ContainerPort struct {
	IP      string `json:"ip,omitempty"`
	Private int    `json:"private"`
	Public  int    `json:"public,omitempty"`
	Proto   string `json:"proto"`
}

// ContainerLabels are the only labels an agent passes on: they name a Compose project and service
// and the Coolify resource a container belongs to. Every other label stays on the host, since
// labels hold secrets in practice (a reverse proxy's basic-auth hashes, for one).
var ContainerLabels = []string{
	"com.docker.compose.project", "com.docker.compose.service",
	"coolify.managed", "coolify.type", "coolify.applicationUuid", "coolify.serviceUuid", "coolify.databaseUuid",
	"coolify.pullRequestId",
}
