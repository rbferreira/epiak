// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/db"
)

// What is stored of a report is bounded field by field, so an agent that is buggy, or not the one
// it was enrolled as, cannot make the database grow by what it sends: a container is a few
// kilobytes at most, and a report 150 of them.
const (
	maxContainerName = 255 // a container's name and image, as stored; the engine allows less
	maxContainerText = 64  // state, health, restart policy, engine version, port protocol
	maxImageID       = 128
	maxContainerID   = 64 // a hexadecimal id
	maxPorts         = 64
	maxLabelValue    = 255
)

// saveContainers keeps the host's last container list (spec 081, part 1), replacing the one
// before. A list of a version this server does not know is ignored; entries past the cap, or
// without a name, are dropped. Part 2 builds the containers table and the engine objects on it.
func (s *Service) saveContainers(ctx context.Context, host string, r *agentproto.ContainerReport) error {
	if r == nil || r.Version != agentproto.ContainerReportVersion {
		return nil
	}
	clean := *r
	clean.Containers = make([]agentproto.Container, 0, min(len(r.Containers), agentproto.MaxContainers))
	for _, c := range r.Containers {
		if len(clean.Containers) == agentproto.MaxContainers {
			clean.Omitted++
			continue
		}
		if c, ok := cleanContainer(c); ok {
			clean.Containers = append(clean.Containers, c)
		}
	}
	clean.Engine = engineText(clip(clean.Engine, maxContainerText))
	clean.EngineVersion = engineText(clip(clean.EngineVersion, maxContainerText))
	raw, err := json.Marshal(clean)
	if err != nil {
		return err
	}
	now := db.FormatTime(s.cfg.Clock.Now())
	return s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		id, err := hostID(ctx, tx, host)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO agent_containers (host_id, report, received_at) VALUES (?, ?, ?)
			ON CONFLICT (host_id) DO UPDATE SET report = excluded.report, received_at = excluded.received_at`, id, string(raw), now)
		return err
	})
}

// Containers is the last container list the host's agent reported and when it came; nil when it
// never sent one.
func (s *Service) Containers(ctx context.Context, host string) (*agentproto.ContainerReport, time.Time, error) {
	var raw, at string
	err := s.cfg.DB.Read().QueryRowContext(ctx, `SELECT c.report, c.received_at FROM agent_containers c
		JOIN hosts h ON h.id = c.host_id WHERE h.name = ?`, host).Scan(&raw, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	var r agentproto.ContainerReport
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, time.Time{}, err
	}
	t, err := db.ParseTime(at)
	return &r, t, err
}

// cleanContainer is c as it may be stored: not at all when it has no name, or a name, image or id
// that cannot be one; otherwise with every text cut to its bound, the ports capped and the labels
// reduced to agentproto.ContainerLabels again (the agent filters them, the server does not trust
// that). Every text keeps only what engineText lets through, and a name that has anything else is
// not a container's name.
func cleanContainer(c agentproto.Container) (agentproto.Container, bool) {
	if c.Name == "" || len(c.Name) > maxContainerName || len(c.Image) > maxContainerName ||
		len(c.EngineName) > maxContainerName || len(c.ID) > maxContainerID || !isHex(c.ID) ||
		engineText(c.Name) != c.Name {
		return c, false
	}
	c.EngineName, c.Image = engineText(c.EngineName), engineText(c.Image)
	c.ImageID = engineText(clip(c.ImageID, maxImageID))
	c.State = engineText(clip(c.State, maxContainerText))
	c.Health = engineText(clip(c.Health, maxContainerText))
	c.RestartPolicy = engineText(clip(c.RestartPolicy, maxContainerText))
	c.NetworkMode = engineText(clip(c.NetworkMode, maxContainerName))
	if len(c.Ports) > maxPorts {
		c.Ports = c.Ports[:maxPorts]
	}
	ports := make([]agentproto.ContainerPort, len(c.Ports))
	for i, p := range c.Ports {
		p.IP, p.Proto = engineText(clip(p.IP, 45)), engineText(clip(p.Proto, maxContainerText))
		ports[i] = p
	}
	c.Ports = ports
	if len(c.Ports) == 0 {
		c.Ports = nil
	}
	var labels map[string]string
	for k, v := range c.Labels {
		if slices.Contains(agentproto.ContainerLabels, k) {
			if labels == nil {
				labels = map[string]string{}
			}
			labels[k] = engineText(clip(v, maxLabelValue))
		}
	}
	c.Labels = labels
	return c, true
}

func isHex(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// clip cuts s to at most n bytes, on a character boundary.
// engineText is s with every character that an engine does not put in a name, an image reference,
// a state, an address or a version turned into "?". Letters, digits and ._:/@+~- stay, so a host
// that lies about its containers can send a word and never a sentence: these fields reach people,
// models and MCP clients unfenced, as host names do (spec 034, #828).
func engineText(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._:/@+~-", r) {
			return r
		}
		return '?'
	}, s)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
