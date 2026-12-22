// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package proxmox

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Version is the cluster's Proxmox VE version.
type Version struct {
	Release string `json:"release"`
	RepoID  string `json:"repoid"`
	Version string `json:"version"`
}

// Resource is one entry of /cluster/resources: a node, a guest (lxc or qemu) or a storage pool.
type Resource struct {
	ID         string  `json:"id"` // node/pve2, qemu/104, lxc/129, storage/pve2/local
	Type       string  `json:"type"`
	Node       string  `json:"node"`
	Status     string  `json:"status"`
	Name       string  `json:"name"`
	VMID       int     `json:"vmid"`
	Template   int     `json:"template"`
	Tags       string  `json:"tags"`
	Level      string  `json:"level"`
	CPU        float64 `json:"cpu"`
	MaxCPU     float64 `json:"maxcpu"`
	Mem        float64 `json:"mem"`
	MaxMem     float64 `json:"maxmem"`
	Disk       float64 `json:"disk"`
	MaxDisk    float64 `json:"maxdisk"`
	NetIn      float64 `json:"netin"`
	NetOut     float64 `json:"netout"`
	DiskRead   float64 `json:"diskread"`
	DiskWrite  float64 `json:"diskwrite"`
	Uptime     float64 `json:"uptime"`
	Storage    string  `json:"storage"`
	Content    string  `json:"content"`
	PluginType string  `json:"plugintype"`
	Shared     int     `json:"shared"`
}

// IsGuest reports whether r is a virtual machine or a container that is not a template.
func (r Resource) IsGuest() bool { return (r.Type == "lxc" || r.Type == "qemu") && r.Template == 0 }

// statusEntry is one entry of /cluster/status.
type statusEntry struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Nodes   int    `json:"nodes"`
	Quorate int    `json:"quorate"`
	Version int    `json:"version"`
	NodeID  int    `json:"nodeid"`
	IP      string `json:"ip"`
	Online  int    `json:"online"`
}

// Cluster is the cluster as /cluster/status sees it. A single node outside a cluster has no
// cluster entry: Name is then empty and the node is its own quorum.
type Cluster struct {
	Name    string
	Nodes   int
	Quorate bool
	Version int
	NodeIDs map[string]int    // by node name
	NodeIPs map[string]string // by node name, the address the cluster knows it by
}

// Snapshot is one read of a cluster. The slow part (start at boot, addresses, backups) is read
// every 15 minutes and carried between reads.
type Snapshot struct {
	At       time.Time
	Version  Version
	Cluster  Cluster
	Nodes    []Resource
	Guests   []Resource
	Storages []Resource
	Slow     *Slow
}

// Slow is what the reader reads every 15 minutes: one request per guest or backup storage.
type Slow struct {
	At          time.Time
	OnBoot      map[string]bool   // by guest id; absent when its configuration was not read
	Addresses   map[string]string // by guest id: the address it is pinged at
	LastBackup  map[int]time.Time // by vmid
	NotBackedUp map[string]bool   // guest ids no backup job covers; nil when unknown
	Errors      map[string]string // what could not be read, by request, for the status
}

// Read reads the cluster once, all of it, as a test of a cluster before or after it is saved.
func (c *Client) Read(ctx context.Context, at time.Time) (*Snapshot, error) {
	s, err := c.readFast(ctx, at)
	if err != nil {
		return nil, err
	}
	s.Slow = c.readSlow(ctx, s, at, nil)
	return s, nil
}

// readFast reads what changes every minute: the cluster's state and every resource's usage.
func (c *Client) readFast(ctx context.Context, at time.Time) (*Snapshot, error) {
	s := &Snapshot{At: at}
	if err := c.get(ctx, "/version", &s.Version); err != nil {
		return nil, err
	}
	var status []statusEntry
	if err := c.get(ctx, "/cluster/status", &status); err != nil {
		return nil, err
	}
	s.Cluster = Cluster{NodeIDs: map[string]int{}, NodeIPs: map[string]string{}}
	nodes := 0
	for _, e := range status {
		switch e.Type {
		case "cluster":
			s.Cluster.Name, s.Cluster.Nodes, s.Cluster.Quorate, s.Cluster.Version = e.Name, e.Nodes, e.Quorate == 1, e.Version
		case "node":
			nodes++
			s.Cluster.NodeIDs[e.Name] = e.NodeID
			s.Cluster.NodeIPs[e.Name] = e.IP
		}
	}
	if s.Cluster.Name == "" { // a standalone node
		s.Cluster.Nodes, s.Cluster.Quorate = nodes, true
	}
	var res []Resource
	if err := c.get(ctx, "/cluster/resources", &res); err != nil {
		return nil, err
	}
	for _, r := range res {
		switch {
		case r.Type == "node":
			s.Nodes = append(s.Nodes, r)
		case r.IsGuest():
			s.Guests = append(s.Guests, r)
		case r.Type == "storage":
			s.Storages = append(s.Storages, r)
		}
	}
	byID := func(a, b Resource) int { return strings.Compare(a.ID, b.ID) }
	slices.SortFunc(s.Nodes, byID)
	slices.SortFunc(s.Guests, byID)
	slices.SortFunc(s.Storages, byID)
	return s, nil
}

// readSlow reads, for the guests of s, whether they start at boot and their addresses, and the
// last backup of each guest. A request that fails is noted and the rest goes on: a guest whose
// agent does not answer must not hide the others' addresses. What a request could not read keeps
// the value of prev, the last slow read, and a node that is not online is not asked about.
func (c *Client) readSlow(ctx context.Context, s *Snapshot, at time.Time, prev *Slow) *Slow {
	out := &Slow{At: at, OnBoot: map[string]bool{}, Addresses: map[string]string{},
		LastBackup: map[int]time.Time{}, Errors: map[string]string{}}
	fail := func(what string, err error) { out.Errors[what] = err.Error() }
	online := map[string]bool{}
	for _, n := range s.Nodes {
		online[n.Node] = n.Status == "online"
	}
	if prev == nil {
		prev = &Slow{}
	}
	for _, g := range s.Guests {
		var cfg map[string]any
		path := fmt.Sprintf("/nodes/%s/%s/%d/config", g.Node, g.Type, g.VMID)
		var err error
		if online[g.Node] {
			err = c.get(ctx, path, &cfg)
		}
		if !online[g.Node] || err != nil {
			if err != nil {
				fail(path, err)
			}
			if v, ok := prev.OnBoot[g.ID]; ok {
				out.OnBoot[g.ID] = v
			}
			if a, ok := prev.Addresses[g.ID]; ok {
				out.Addresses[g.ID] = a
			}
			continue
		}
		out.OnBoot[g.ID] = truthy(cfg["onboot"])
		addr, failed := "", false
		if g.Status == "running" {
			if g.Type == "lxc" {
				var ifs []iface
				path = fmt.Sprintf("/nodes/%s/lxc/%d/interfaces", g.Node, g.VMID)
				if err := c.get(ctx, path, &ifs); err != nil {
					fail(path, err)
					failed = true
				}
				addr = pickAddress(ifs)
			} else if agentEnabled(cfg["agent"]) {
				var r struct {
					Result []iface `json:"result"`
				}
				path = fmt.Sprintf("/nodes/%s/qemu/%d/agent/network-get-interfaces", g.Node, g.VMID)
				if err := c.get(ctx, path, &r); err != nil {
					fail(path, err)
					failed = true
				}
				addr = pickAddress(r.Result)
			}
		}
		if addr == "" && g.Type == "lxc" {
			addr = staticAddress(cfg) // a stopped container still has the address it is configured with
		}
		if addr == "" && failed {
			addr = prev.Addresses[g.ID] // the request failed: not knowing is not "has none"
		}
		if addr != "" {
			out.Addresses[g.ID] = addr
		}
	}
	seen := map[string]bool{}
	listed := true
	for _, st := range s.Storages {
		if !slices.Contains(strings.Split(st.Content, ","), "backup") || st.Status != "available" || !online[st.Node] {
			continue
		}
		key := st.ID
		if st.Shared == 1 { // one listing for a storage every node shares
			key = st.Storage
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		var files []struct {
			VMID  int   `json:"vmid"`
			CTime int64 `json:"ctime"`
		}
		path := fmt.Sprintf("/nodes/%s/storage/%s/content?content=backup", st.Node, st.Storage)
		if err := c.get(ctx, path, &files); err != nil {
			fail(path, err)
			listed = false
			continue
		}
		for _, f := range files {
			if t := time.Unix(f.CTime, 0); f.VMID > 0 && t.After(out.LastBackup[f.VMID]) {
				out.LastBackup[f.VMID] = t
			}
		}
	}
	if !listed { // a listing is missing: the last backups it held stay until it answers
		for id, t := range prev.LastBackup {
			if t.After(out.LastBackup[id]) {
				out.LastBackup[id] = t
			}
		}
	}
	var nb []struct {
		Type string `json:"type"`
		VMID int    `json:"vmid"`
	}
	if err := c.get(ctx, "/cluster/backup-info/not-backed-up", &nb); err != nil {
		fail("/cluster/backup-info/not-backed-up", err)
		out.NotBackedUp = prev.NotBackedUp
	} else {
		out.NotBackedUp = map[string]bool{}
		for _, g := range nb {
			out.NotBackedUp[fmt.Sprintf("%s/%d", g.Type, g.VMID)] = true
		}
	}
	return out
}

func truthy(v any) bool {
	switch x := v.(type) {
	case float64:
		return x != 0
	case string:
		return x == "1"
	case bool:
		return x
	}
	return false
}

// agentEnabled reads a virtual machine's "agent" option: "1", or "enabled=1,…".
func agentEnabled(v any) bool {
	if truthy(v) {
		return true
	}
	s, _ := v.(string)
	for _, part := range strings.Split(s, ",") {
		if part == "1" || part == "enabled=1" {
			return true
		}
	}
	return false
}

// iface is a guest's interface as the container API and the guest agent both describe it.
type iface struct {
	Name      string `json:"name"`
	Addresses []struct {
		Address string `json:"ip-address"`
		Type    string `json:"ip-address-type"` // inet or ipv4, inet6 or ipv6
	} `json:"ip-addresses"`
}

// virtualIface are interfaces whose addresses are not the guest's own: bridges, containers'
// networks, overlays and tunnels.
var virtualIface = regexp.MustCompile(`^(lo|docker.*|br-.*|veth.*|virbr.*|cni.*|flannel.*|cali.*|vxlan.*|kube.*|tunl.*|tailscale.*|wg.*|zt.*|cilium.*|lxc.*|lxd.*)$`)

// pickAddress returns the first IPv4 address, not loopback or link-local, of an interface that is
// the guest's own; "" when it has none.
func pickAddress(ifs []iface) string {
	for _, i := range ifs {
		if virtualIface.MatchString(i.Name) {
			continue
		}
		for _, a := range i.Addresses {
			ip := net.ParseIP(a.Address)
			if ip == nil || ip.To4() == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			return ip.String()
		}
	}
	return ""
}

var staticIP = regexp.MustCompile(`(?:^|,)ip=([0-9.]+)/`)

// staticAddress is the first static IPv4 address of a container's configured interfaces.
func staticAddress(cfg map[string]any) string {
	for i := 0; i < 32; i++ {
		s, _ := cfg[fmt.Sprintf("net%d", i)].(string)
		if m := staticIP.FindStringSubmatch(s); m != nil {
			return m[1]
		}
	}
	return ""
}
