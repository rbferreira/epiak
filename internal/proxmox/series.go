// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package proxmox

import (
	"slices"
	"strconv"
	"strings"
)

// Sample is one series of a read and its value. Labels are name, value pairs sorted by name,
// __name__ first, as store.Labels takes them.
type Sample struct {
	Labels []string
	Value  float64
}

// Get returns the value of a label, or "".
func (s Sample) Get(name string) string {
	for i := 0; i+1 < len(s.Labels); i += 2 {
		if s.Labels[i] == name {
			return s.Labels[i+1]
		}
	}
	return ""
}

// Key identifies the series among a read's.
func (s Sample) Key() string { return strings.Join(s.Labels, "\xff") }

// Series turns a read into series named as the community exporter (prometheus-pve-exporter)
// names them, so its dashboards keep working (Principle IV). Every series carries the cluster's
// name in Epiak, and those of a node, a guest or a node's storage the host they belong to, when
// hostOf knows it. The exporter's _total duplicates, HA, lock and subscription series are left
// out: nothing in the packages reads them.
func (s *Snapshot) Series(cluster string, hostOf func(id string) string) []Sample {
	var out []Sample
	add := func(name string, v float64, host string, kv ...string) {
		pairs := append([]string{"__name__", name, "cluster", cluster}, kv...)
		if host != "" {
			pairs = append(pairs, "host", host)
		}
		out = append(out, Sample{Labels: sortPairs(pairs), Value: v})
	}
	host := func(id string) string {
		if hostOf == nil {
			return ""
		}
		return hostOf(id)
	}
	usage := func(r Resource, h string) {
		add("pve_cpu_usage_ratio", r.CPU, h, "id", r.ID)
		add("pve_cpu_usage_limit", r.MaxCPU, h, "id", r.ID)
		add("pve_memory_usage_bytes", r.Mem, h, "id", r.ID)
		add("pve_memory_size_bytes", r.MaxMem, h, "id", r.ID)
		add("pve_disk_usage_bytes", r.Disk, h, "id", r.ID)
		add("pve_disk_size_bytes", r.MaxDisk, h, "id", r.ID)
		add("pve_uptime_seconds", r.Uptime, h, "id", r.ID)
	}

	if c := s.Cluster; c.Name != "" {
		id := "cluster/" + c.Name
		add("pve_up", b2f(c.Quorate), "", "id", id)
		add("pve_cluster_info", 1, "", "id", id, "nodes", strconv.Itoa(c.Nodes),
			"quorate", strconv.Itoa(int(b2f(c.Quorate))), "version", strconv.Itoa(c.Version))
		if s.Slow != nil && s.Slow.NotBackedUp != nil {
			add("pve_not_backed_up_total", float64(len(s.Slow.NotBackedUp)), "", "id", id)
		}
	}
	add("pve_version_info", 1, "", "release", s.Version.Release, "repoid", s.Version.RepoID, "version", s.Version.Version)

	for _, n := range s.Nodes {
		h := host(n.ID)
		add("pve_up", b2f(n.Status == "online"), h, "id", n.ID)
		usage(n, h)
		add("pve_node_info", 1, h, "id", n.ID, "level", n.Level, "name", n.Node,
			"nodeid", strconv.Itoa(s.Cluster.NodeIDs[n.Node]))
	}
	for _, g := range s.Guests {
		h := host(g.ID)
		add("pve_up", b2f(g.Status == "running"), h, "id", g.ID)
		usage(g, h)
		add("pve_network_receive_bytes", g.NetIn, h, "id", g.ID)
		add("pve_network_transmit_bytes", g.NetOut, h, "id", g.ID)
		add("pve_disk_read_bytes", g.DiskRead, h, "id", g.ID)
		add("pve_disk_write_bytes", g.DiskWrite, h, "id", g.ID)
		add("pve_guest_info", 1, h, "id", g.ID, "name", g.Name, "node", g.Node, "tags", g.Tags, "template", "0", "type", g.Type)
		if sl := s.Slow; sl != nil {
			if on, ok := sl.OnBoot[g.ID]; ok {
				add("pve_onboot_status", b2f(on), h, "id", g.ID, "node", g.Node, "type", g.Type)
			}
			if sl.NotBackedUp[g.ID] {
				add("pve_not_backed_up_info", 1, h, "id", g.ID)
			}
			if t, ok := sl.LastBackup[g.VMID]; ok {
				add("pve_guest_last_backup_timestamp_seconds", float64(t.Unix()), h, "id", g.ID)
			}
		}
	}
	for _, st := range s.Storages {
		h := host("node/" + st.Node)
		add("pve_up", b2f(st.Status == "available"), h, "id", st.ID)
		add("pve_disk_usage_bytes", st.Disk, h, "id", st.ID)
		add("pve_disk_size_bytes", st.MaxDisk, h, "id", st.ID)
		add("pve_storage_shared", float64(st.Shared), h, "id", st.ID)
		content := strings.Split(st.Content, ",") // sorted, as the exporter writes it
		slices.Sort(content)
		add("pve_storage_info", 1, h, "content", strings.Join(content, ","), "id", st.ID, "node", st.Node,
			"plugintype", st.PluginType, "storage", st.Storage)
	}
	return out
}

// sortPairs orders name, value pairs by name.
func sortPairs(p []string) []string {
	idx := make([]int, len(p)/2)
	for i := range idx {
		idx[i] = i * 2
	}
	slices.SortFunc(idx, func(a, b int) int { return strings.Compare(p[a], p[b]) })
	out := make([]string, 0, len(p))
	for _, i := range idx {
		out = append(out, p[i], p[i+1])
	}
	return out
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
