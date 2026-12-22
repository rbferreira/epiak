// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/rbferreira/epiak/pluginkit"
)

type client struct {
	base    string // https://console/proxy/network/api/s/<site>
	site    string
	key     string
	clients bool
}

var siteName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func newClient(s pluginkit.Settings) (*client, error) {
	raw := strings.TrimRight(s.String("url"), "/")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, pluginkit.Errorf("bad_url", "the address %q must be https://address of the console", raw)
	}
	key := strings.TrimSpace(s.String("api_key"))
	if key == "" {
		return nil, pluginkit.Errorf("no_key", "the API key is required")
	}
	site := strings.TrimSpace(s.String("site"))
	if site == "" {
		site = "default"
	}
	if !siteName.MatchString(site) {
		return nil, pluginkit.Errorf("bad_site", "the site %q is not a UniFi site name", site)
	}
	return &client{base: u.String() + "/proxy/network/api/s/" + site, site: site, key: key, clients: s.Bool("clients")}, nil
}

// get reads path's "data" into out. 401 and 403 are a refused key; the Network application answers
// an unknown site with 401 too, and "api.err.NoSiteContext".
func (c *client) get(path string, out any) error {
	resp, err := pluginkit.Get(c.base+path, map[string]string{"X-API-KEY": c.key, "Accept": "application/json"})
	if err != nil {
		return err
	}
	var env struct {
		Meta struct {
			RC  string `json:"rc"`
			Msg string `json:"msg"`
		} `json:"meta"`
		Data json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal(resp.Body, &env)
	switch {
	case strings.Contains(env.Meta.Msg, "NoSiteContext"): // answered with 401, so before the key
		return pluginkit.Errorf("no_site", "the console has no site %q", c.site)
	case resp.Status == 401 || resp.Status == 403:
		return pluginkit.Errorf("key_refused", "the console refused the API key")
	case resp.Status == 404:
		return pluginkit.Errorf("not_unifi_os", "%s is not a UniFi OS console's Network API", path)
	case resp.Status != 200:
		return pluginkit.Errorf(fmt.Sprintf("http_%d", resp.Status), "%s answered HTTP %d", path, resp.Status)
	case env.Data == nil:
		return pluginkit.Errorf("bad_json", "%s: no data", path)
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return pluginkit.Errorf("bad_json", "%s: %v", path, err)
	}
	return nil
}

// admin is the key's administrator, as the site sees it.
type admin struct {
	Role    string `json:"site_role"`
	IsSuper bool   `json:"is_super"`
}

func (a admin) canWrite() bool { return a.IsSuper || a.Role == "admin" }

func (c *client) self() (admin, error) {
	var out []admin
	if err := c.get("/self", &out); err != nil {
		return admin{}, err
	}
	if len(out) == 0 {
		return admin{}, nil
	}
	return out[0], nil
}

// num is a number the Network API sends as a number or as a string ("22.8").
type num struct {
	v  float64
	ok bool
}

func (n *num) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil // a value the API changed shape of is left out, not a failed read
	}
	n.v, n.ok = v, true
	return nil
}

type port struct {
	Idx       int    `json:"port_idx"`
	Name      string `json:"name"`
	Up        bool   `json:"up"`
	Speed     num    `json:"speed"`
	RxBytes   num    `json:"rx_bytes"`
	TxBytes   num    `json:"tx_bytes"`
	RxErrors  num    `json:"rx_errors"`
	TxErrors  num    `json:"tx_errors"`
	RxDropped num    `json:"rx_dropped"`
	PoE       *bool  `json:"port_poe"`
	PoEPower  num    `json:"poe_power"`
	LinkDown  num    `json:"link_down_count"`
	IsUplink  bool   `json:"is_uplink"`
}

type radio struct {
	Radio   string `json:"radio"`
	Channel num    `json:"channel"`
	Clients num    `json:"num_sta"`
	CU      num    `json:"cu_total"`
}

type wan struct {
	IP           string `json:"ip"`
	Up           bool   `json:"up"`
	Speed        num    `json:"speed"`
	Latency      num    `json:"latency"`
	Availability num    `json:"availability"`
}

type device struct {
	MAC         string `json:"mac"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Model       string `json:"model"`
	IP          string `json:"ip"`
	LanIP       string `json:"lan_ip"`
	Version     string `json:"version"`
	State       int    `json:"state"`
	Adopted     bool   `json:"adopted"`
	Uptime      num    `json:"uptime"`
	Clients     num    `json:"num_sta"`
	Upgradable  bool   `json:"upgradable"`
	HasTemp     bool   `json:"has_temperature"`
	Temperature num    `json:"general_temperature"`
	Stats       struct {
		CPU num `json:"cpu"`
		Mem num `json:"mem"`
	} `json:"system-stats"`
	Uplink struct {
		Type  string `json:"type"`
		MAC   string `json:"uplink_mac"`
		Speed num    `json:"speed"`
	} `json:"uplink"`
	Ports  []port  `json:"port_table"`
	Radios []radio `json:"radio_table_stats"`
	WAN1   *wan    `json:"wan1"`
	WAN2   *wan    `json:"wan2"`

	partial bool // only its identity could be decoded: no metrics
}

// The loose readers below serve a device that does not decode as a whole: a value of another type
// is left out (text), false (flag) or unknown (state), never a failed read.
func looseStr(v any) string { s, _ := v.(string); return s }

func looseBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x == "true" || x == "1"
	}
	return false
}

func looseInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		if f, err := strconv.ParseFloat(x, 64); err == nil {
			return int(f)
		}
	}
	return -1 // not a state the Network application has: unknown
}

// kind is the first part of a device's id: what the Network application calls its type.
func (d device) kind() string {
	switch d.Type {
	case "uap":
		return "ap"
	case "usw":
		return "switch"
	case "udm", "ugw", "uxg":
		return "gateway"
	}
	return "device"
}

func (d device) id() string { return d.kind() + "/" + strings.ToLower(d.MAC) }

func (d device) address() string {
	if d.kind() == "gateway" && d.LanIP != "" {
		return d.LanIP // a gateway's ip is its WAN address
	}
	return d.IP
}

// state follows the Network application's device states: 1 connected; 0 disconnected and 6
// heartbeat missed are down; the others (pending, upgrading, provisioning, adopting) are passing.
func (d device) state() string {
	switch d.State {
	case 1:
		return pluginkit.StateUp
	case 0, 6:
		return pluginkit.StateDown
	}
	return pluginkit.StateUnknown
}

func (d device) name() string {
	if n := strings.TrimSpace(d.Name); n != "" {
		return n
	}
	m := strings.ReplaceAll(strings.ToLower(d.MAC), ":", "")
	if len(m) > 6 {
		m = m[len(m)-6:]
	}
	return strings.TrimSpace(d.Model + " " + m)
}

func (c *client) devices() ([]device, error) {
	var raw []json.RawMessage
	if err := c.get("/stat/device", &raw); err != nil {
		return nil, err
	}
	var out []device
	for _, r := range raw {
		var m map[string]any
		if json.Unmarshal(r, &m) != nil {
			continue // an entry that is no object is no device
		}
		// A device that fails to decode is not a device that is gone: a dropped device is a deleted host.
		// Its identity is read tolerantly and it stays, without metrics; one whose MAC cannot be read
		// at all is an error of the read.
		mac, isStr := m["mac"].(string)
		if _, has := m["mac"]; has && !isStr {
			return nil, pluginkit.Errorf("bad_json", "/stat/device: a device whose mac is not text")
		}
		if mac == "" || !looseBool(m["adopted"]) {
			continue
		}
		var d device
		if json.Unmarshal(r, &d) != nil {
			d = device{MAC: mac, Name: looseStr(m["name"]), Type: looseStr(m["type"]), Model: looseStr(m["model"]),
				IP: looseStr(m["ip"]), LanIP: looseStr(m["lan_ip"]), Version: looseStr(m["version"]),
				State: looseInt(m["state"]), Adopted: true, partial: true}
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id() < out[j].id() })
	return out, nil
}

type station struct {
	MAC      string `json:"mac"`
	Name     string `json:"name"`
	Hostname string `json:"hostname"`
	IP       string `json:"ip"`
	Wired    bool   `json:"is_wired"`
	APMAC    string `json:"ap_mac"`
	SwMAC    string `json:"sw_mac"`
	SwPort   num    `json:"sw_port"`
	VLAN     num    `json:"vlan"`
}

func (c *client) discover() ([]pluginkit.Object, error) {
	devs, err := c.devices()
	if err != nil {
		return nil, err
	}
	idOf := map[string]string{} // mac → id
	nameOf := map[string]string{}
	for _, d := range devs {
		idOf[strings.ToLower(d.MAC)] = d.id()
		nameOf[strings.ToLower(d.MAC)] = d.name()
	}
	out := make([]pluginkit.Object, 0, len(devs))
	for _, d := range devs {
		o := pluginkit.Object{
			ID: d.id(), Kind: pluginkit.KindDevice, Name: d.name(), State: d.state(),
			Parent:      idOf[strings.ToLower(d.Uplink.MAC)],
			Identifiers: map[string]string{"mac": strings.ToLower(d.MAC)},
			Labels:      map[string]string{"type": d.kind(), "model": d.Model, "firmware": d.Version, "site": c.site},
			Metrics:     metricsOf(d),
		}
		if o.Parent == o.ID {
			o.Parent = ""
		}
		if a := d.address(); a != "" {
			o.Addresses = []string{a}
		}
		out = append(out, o)
	}
	if !c.clients {
		return out, nil
	}
	var stas []station
	if err := c.get("/stat/sta", &stas); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, s := range stas {
		mac := strings.ToLower(s.MAC)
		if mac == "" || seen[mac] || idOf[mac] != "" {
			continue
		}
		seen[mac] = true
		name := strings.TrimSpace(s.Name)
		if name == "" {
			name = strings.TrimSpace(s.Hostname)
		}
		if name == "" {
			name = mac
		}
		o := pluginkit.Object{
			ID: "client/" + mac, Kind: pluginkit.KindDevice, Name: name, State: pluginkit.StateUp,
			Identifiers: map[string]string{"mac": mac},
			Labels:      map[string]string{"type": "client", "site": c.site},
		}
		if s.Wired {
			o.Parent = idOf[strings.ToLower(s.SwMAC)]
			o.Switch = nameOf[strings.ToLower(s.SwMAC)]
			if s.SwPort.ok {
				o.Port = strconv.Itoa(int(s.SwPort.v))
			}
		} else {
			o.Parent = idOf[strings.ToLower(s.APMAC)]
		}
		if s.VLAN.ok {
			o.VLAN = int(s.VLAN.v)
		}
		if s.IP != "" {
			o.Addresses = []string{s.IP}
		}
		out = append(out, o)
	}
	return out, nil
}

// exposition writes samples in the Prometheus text format, one TYPE line per name.
type exposition struct {
	b     strings.Builder
	typed map[string]bool
}

func (e *exposition) add(name string, v float64, labels ...string) {
	if e.typed == nil {
		e.typed = map[string]bool{}
	}
	if !e.typed[name] {
		e.typed[name] = true
		t := "gauge"
		if strings.HasSuffix(name, "_total") {
			t = "counter"
		}
		fmt.Fprintf(&e.b, "# TYPE %s %s\n", name, t)
	}
	e.b.WriteString(name)
	if len(labels) > 0 {
		e.b.WriteByte('{')
		for i := 0; i+1 < len(labels); i += 2 {
			if i > 0 {
				e.b.WriteByte(',')
			}
			e.b.WriteString(labels[i] + `="` + escape(labels[i+1]) + `"`)
		}
		e.b.WriteByte('}')
	}
	e.b.WriteByte(' ')
	e.b.WriteString(strconv.FormatFloat(v, 'g', -1, 64))
	e.b.WriteByte('\n')
}

// escape writes a label value the way the text format reads it: backslash, quote and new line
// escaped, other control characters dropped.
func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == '"':
			b.WriteString(`\"`)
		case r == '\n':
			b.WriteString(`\n`)
		case r < 0x20 || r == 0x7f:
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// metricsOf is a device's measures: names start with unifi_ and carry no host label, which Epiak
// adds (spec 074, User Story 3). Each family is written whole before the next, as the text format
// asks.
func metricsOf(d device) string {
	if d.partial {
		return ""
	}
	var e exposition
	e.add("unifi_device_up", b2f(d.State == 1))
	if d.Uptime.ok {
		e.add("unifi_device_uptime_seconds", d.Uptime.v)
	}
	if d.Stats.CPU.ok {
		e.add("unifi_device_cpu_percent", d.Stats.CPU.v)
	}
	if d.Stats.Mem.ok {
		e.add("unifi_device_memory_percent", d.Stats.Mem.v)
	}
	if d.HasTemp && d.Temperature.ok {
		e.add("unifi_device_temperature_celsius", d.Temperature.v)
	}
	if d.Clients.ok {
		e.add("unifi_device_clients", d.Clients.v)
	}
	e.add("unifi_device_upgradable", b2f(d.Upgradable))
	if d.Uplink.Type != "" {
		if d.Uplink.Speed.ok {
			e.add("unifi_uplink_speed_mbps", d.Uplink.Speed.v)
		}
		e.add("unifi_uplink_wireless", b2f(d.Uplink.Type == "wireless"))
	}

	ports := slices.Clone(d.Ports)
	sort.SliceStable(ports, func(i, j int) bool { return ports[i].Idx < ports[j].Idx })
	pl := func(p port) []string { return []string{"port", strconv.Itoa(p.Idx), "name", p.Name} }
	family := func(name string, val func(p port) (float64, bool)) {
		for _, p := range ports {
			if v, ok := val(p); ok {
				e.add(name, v, pl(p)...)
			}
		}
	}
	counter := func(n num) (float64, bool) { return n.v, n.ok }
	family("unifi_port_up", func(p port) (float64, bool) { return b2f(p.Up), true })
	family("unifi_port_speed_mbps", func(p port) (float64, bool) {
		if !p.Up {
			return 0, true // a port that is down reports its last speed, or 10
		}
		return counter(p.Speed)
	})
	family("unifi_port_receive_bytes_total", func(p port) (float64, bool) { return counter(p.RxBytes) })
	family("unifi_port_transmit_bytes_total", func(p port) (float64, bool) { return counter(p.TxBytes) })
	family("unifi_port_receive_errors_total", func(p port) (float64, bool) { return counter(p.RxErrors) })
	family("unifi_port_transmit_errors_total", func(p port) (float64, bool) { return counter(p.TxErrors) })
	family("unifi_port_receive_dropped_total", func(p port) (float64, bool) { return counter(p.RxDropped) })
	family("unifi_port_poe_watts", func(p port) (float64, bool) {
		if p.PoE == nil || !*p.PoE {
			return 0, false
		}
		return counter(p.PoEPower)
	})
	family("unifi_port_link_down_total", func(p port) (float64, bool) { return counter(p.LinkDown) })
	family("unifi_port_uplink", func(p port) (float64, bool) { return b2f(p.IsUplink), p.IsUplink })

	radios := slices.Clone(d.Radios)
	sort.SliceStable(radios, func(i, j int) bool { return radios[i].Radio < radios[j].Radio })
	rfamily := func(name string, val func(r radio) num) {
		for _, r := range radios {
			if n := val(r); n.ok && r.Radio != "" {
				e.add(name, n.v, "radio", r.Radio)
			}
		}
	}
	rfamily("unifi_radio_clients", func(r radio) num { return r.Clients })
	rfamily("unifi_radio_channel", func(r radio) num { return r.Channel })
	rfamily("unifi_radio_utilization_percent", func(r radio) num { return r.CU })

	wans := []struct {
		name string
		w    *wan
	}{{"wan1", d.WAN1}, {"wan2", d.WAN2}}
	wfamily := func(name string, val func(w *wan) (float64, bool)) {
		for _, x := range wans {
			if x.w == nil {
				continue
			}
			if v, ok := val(x.w); ok {
				e.add(name, v, "wan", x.name)
			}
		}
	}
	wfamily("unifi_wan_up", func(w *wan) (float64, bool) { return b2f(w.Up), true })
	wfamily("unifi_wan_latency_ms", func(w *wan) (float64, bool) { return w.Latency.v, w.Latency.ok })
	wfamily("unifi_wan_availability_percent", func(w *wan) (float64, bool) { return w.Availability.v, w.Availability.ok })
	wfamily("unifi_wan_speed_mbps", func(w *wan) (float64, bool) { return w.Speed.v, w.Speed.ok })
	return e.b.String()
}
