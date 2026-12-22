// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/pluginkit"
)

// slowBudget is how long the reads of each guest's configuration may take before the plugin stops
// asking and answers with what it has: a call has 30 s by default, and a node that stopped answering
// would otherwise spend them all.
const slowBudget = 20 * time.Second

type client struct {
	base string // https://host:8006/api2/json
	auth string
	now  func() time.Time
}

func newClient(s pluginkit.Settings) (*client, error) {
	raw := strings.TrimRight(s.String("url"), "/")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, pluginkit.Errorf("bad_url", "the address %q must be https://address:8006", raw)
	}
	id, secret := s.String("token_id"), s.String("secret")
	if id == "" || secret == "" {
		return nil, pluginkit.Errorf("no_token", "the API token ID and secret are required")
	}
	return &client{base: u.String() + "/api2/json", auth: "PVEAPIToken=" + id + "=" + secret, now: time.Now}, nil
}

// get reads path's "data" into out. A 401 is a refused token; any other status but 200 is
// http_<status>, as the built-in reader's HTTPError.
func (c *client) get(path string, out any) error {
	resp, err := pluginkit.Get(c.base+path, map[string]string{"Authorization": c.auth, "Accept": "application/json"})
	if err != nil {
		return err
	}
	switch {
	case resp.Status == 401:
		return pluginkit.Errorf("token_refused", "Proxmox VE refused the API token")
	case resp.Status != 200:
		return pluginkit.Errorf(fmt.Sprintf("http_%d", resp.Status), "%s answered HTTP %d", path, resp.Status)
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &env); err != nil {
		return pluginkit.Errorf("bad_json", "%s: %v", path, err)
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return pluginkit.Errorf("bad_json", "%s: %v", path, err)
	}
	return nil
}

// check makes the first contact. Every privilege of the built-in PVEAuditor role ends in ".Audit";
// anything else could change the cluster, and Epiak refuses a token that can (Principle VI).
func (c *client) check() (string, error) {
	var v struct {
		Version string `json:"version"`
	}
	if err := c.get("/version", &v); err != nil {
		return "", err
	}
	var perms map[string]map[string]int
	if err := c.get("/access/permissions", &perms); err != nil {
		return "", err
	}
	for _, privs := range perms {
		for p, granted := range privs {
			if granted != 0 && !strings.HasSuffix(p, ".Audit") {
				return "", pluginkit.Errorf("token_not_read_only", "the token has the privilege %s, which is not read-only: use a token with the PVEAuditor role", p)
			}
		}
	}
	return v.Version, nil
}

// resource is one entry of /cluster/resources.
type resource struct {
	ID       string `json:"id"` // node/pve1, qemu/104, lxc/129
	Type     string `json:"type"`
	Node     string `json:"node"`
	Status   string `json:"status"`
	Name     string `json:"name"`
	VMID     int    `json:"vmid"`
	Template int    `json:"template"`
	Tags     string `json:"tags"`
}

func (r resource) isGuest() bool { return (r.Type == "lxc" || r.Type == "qemu") && r.Template == 0 }

// statusEntry is one entry of /cluster/status.
type statusEntry struct {
	Type string `json:"type"`
	Name string `json:"name"`
	IP   string `json:"ip"`
}

// guestInfo is what the slow part reads about one guest.
type guestInfo struct {
	unread  bool // its configuration was not read (a failed request, or no time left): the state is not known
	onBoot  bool
	address string
	mac     string
}

func (c *client) discover() ([]pluginkit.Object, error) {
	start := c.now()
	var status []statusEntry
	if err := c.get("/cluster/status", &status); err != nil {
		return nil, err
	}
	cluster, ips := "", map[string]string{}
	for _, e := range status {
		switch e.Type {
		case "cluster":
			cluster = e.Name
		case "node":
			ips[e.Name] = e.IP
		}
	}
	var res []resource
	if err := c.get("/cluster/resources", &res); err != nil {
		return nil, err
	}
	var nodes, guests []resource
	online := map[string]bool{}
	for _, r := range res {
		switch {
		case r.Type == "node":
			nodes = append(nodes, r)
			online[r.Node] = r.Status == "online"
		case r.isGuest():
			guests = append(guests, r)
		}
	}
	byID := func(a, b resource) int { return strings.Compare(a.ID, b.ID) }
	slices.SortFunc(nodes, byID)
	slices.SortFunc(guests, byID)

	out := make([]pluginkit.Object, 0, len(nodes)+len(guests))
	for _, n := range nodes {
		o := pluginkit.Object{
			ID: n.ID, Kind: pluginkit.KindNode, Name: n.Node, State: pluginkit.StateDown,
			Labels:      labels("node", n, cluster),
			Identifiers: map[string]string{"hostname": n.Node},
		}
		if n.Status == "online" {
			o.State = pluginkit.StateUp
		}
		if ip := ips[n.Node]; ip != "" {
			o.Addresses = []string{ip}
		}
		out = append(out, o)
	}
	late := 0
	for _, g := range guests {
		var info guestInfo
		switch {
		case !online[g.Node]:
			// A node Proxmox VE lost does not answer for its guests: asking would spend the call's
			// time on requests that fail. Its guests are held under the node's own failure.
		case c.now().Sub(start) > slowBudget:
			late++
			info.unread = true
		default:
			info = c.readGuest(g)
		}
		o := pluginkit.Object{
			ID: g.ID, Kind: pluginkit.KindGuest, Name: g.Name, Parent: "node/" + g.Node,
			State:       guestState(g, info),
			Labels:      labels(g.Type, g, cluster),
			Identifiers: map[string]string{"proxmox.vmid": strconv.Itoa(g.VMID)},
		}
		if g.Type == "lxc" {
			o.Kind = pluginkit.KindContainer
		}
		if info.address != "" {
			o.Addresses = []string{info.address}
		}
		if info.mac != "" {
			o.Identifiers["mac"] = info.mac
		}
		out = append(out, o)
	}
	if late > 0 {
		pluginkit.Warnf("%d guests were not read in %s: their addresses and start-at-boot are missing from this answer", late, slowBudget)
	}
	return out, nil
}

func labels(typ string, r resource, cluster string) map[string]string {
	l := map[string]string{"type": typ, "node": r.Node}
	if cluster != "" {
		l["cluster"] = cluster
	}
	if r.Tags != "" {
		l["tags"] = r.Tags
	}
	return l
}

// guestState is the state of a guest. Running is up. Otherwise the built-in reader reports the guest
// failing when it starts at boot (and when it was seen running, which a plugin cannot remember: the
// spec's known difference 2), and quiet when it does not.
func guestState(g resource, info guestInfo) string {
	switch {
	case g.Status == "running":
		return pluginkit.StateUp
	case info.unread:
		return pluginkit.StateUnknown // not reading its start-at-boot is not "does not start at boot"
	case info.onBoot:
		return pluginkit.StateDown
	case g.Status == "unknown":
		return pluginkit.StateUnknown
	}
	return pluginkit.StateStopped
}

// readGuest reads a guest's configuration and, when it runs, its addresses. A request that fails is
// skipped and the rest goes on: a guest whose agent does not answer must not hide the others.
func (c *client) readGuest(g resource) guestInfo {
	var cfg map[string]any
	path := fmt.Sprintf("/nodes/%s/%s/%d/config", url.PathEscape(g.Node), g.Type, g.VMID)
	if err := c.get(path, &cfg); err != nil {
		pluginkit.Debugf("%s: %v", path, err)
		return guestInfo{unread: true}
	}
	info := guestInfo{onBoot: truthy(cfg["onboot"]), mac: firstMAC(cfg)}
	if g.Status == "running" {
		var ifs []iface
		switch {
		case g.Type == "lxc":
			p := fmt.Sprintf("/nodes/%s/lxc/%d/interfaces", url.PathEscape(g.Node), g.VMID)
			if err := c.get(p, &ifs); err != nil {
				pluginkit.Debugf("%s: %v", p, err)
			}
		case agentEnabled(cfg["agent"]):
			var r struct {
				Result []iface `json:"result"`
			}
			p := fmt.Sprintf("/nodes/%s/qemu/%d/agent/network-get-interfaces", url.PathEscape(g.Node), g.VMID)
			if err := c.get(p, &r); err != nil {
				pluginkit.Debugf("%s: %v", p, err)
			}
			ifs = r.Result
		}
		info.address = pickAddress(ifs)
	}
	if info.address == "" && g.Type == "lxc" {
		info.address = staticAddress(cfg) // a stopped container still has the address it is configured with
	}
	return info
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

var macPattern = regexp.MustCompile(`(?i)\b([0-9a-f]{2}(?::[0-9a-f]{2}){5})\b`)

// firstMAC is the MAC address of the guest's first network card, lower-case: "hwaddr=" in a
// container's net0, "virtio=" (or another model) in a virtual machine's. "" when it has none.
func firstMAC(cfg map[string]any) string {
	for i := 0; i < 32; i++ {
		s, _ := cfg[fmt.Sprintf("net%d", i)].(string)
		if m := macPattern.FindStringSubmatch(s); m != nil {
			return strings.ToLower(m[1])
		}
	}
	return ""
}
