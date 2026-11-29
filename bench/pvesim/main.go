// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command pvesim simulates a Proxmox VE cluster for the resource benchmark (spec 005, research
// R12): the API requests Epiak's reader makes, answered over TLS with a self-signed certificate,
// for -nodes nodes and -guests guests. The first -adopt guests are named host-000, host-001…, so
// the reader adopts the benchmark's hosts, as it adopts guests that already run an agent; the rest
// are stopped and not set to start at boot, so the reader creates them in maintenance. Nodes
// answer at 127.0.0.1, or at -node-net.1, .2… Every value is synthetic; no real environment is
// involved.
//
// It writes its certificate's fingerprint to -fingerprint, for adding the cluster.
//
// With -control, it also takes, on a plain HTTP address, the changes the reader must follow (spec
// 005, T021), each a POST with query parameters:
//
//	/migrate?guest=host-003&node=pve-01   the guest now runs on that node
//	/node?name=pve-02&online=0            the node offline, its guests and storages unknown; 1 back
//	/backup?guest=host-004&age=72h        the guest's last backup that old
//	/storage?node=pve-00&name=local&used=0.9  the storage that full
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"log"
	"math"
	"math/big"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/proxmox"
)

type cluster struct {
	mu      sync.Mutex
	nodes   []string
	ips     map[string]string
	offline map[string]bool
	guests  []guest
	backup  map[int]time.Duration // the age of a guest's last backup, when set by /backup
	used    map[string]float64    // node/storage → share used, when set by /storage
	start   time.Time
}

type guest struct {
	vmid    int
	kind    string // lxc or qemu
	name    string
	node    string
	running bool
}

func main() {
	listen := flag.String("listen", "127.0.0.1:18006", "address to serve the API on")
	nodes := flag.Int("nodes", 10, "number of nodes")
	guests := flag.Int("guests", 200, "number of guests")
	adopt := flag.Int("adopt", 190, "the first N guests are named host-000… and run")
	fpFile := flag.String("fingerprint", "", "file to write the certificate's SHA-256 fingerprint to")
	nodeNet := flag.String("node-net", "", "nodes answer at <node-net>.1, .2… instead of 127.0.0.1")
	control := flag.String("control", "", "plain HTTP address for the scenario changes")
	flag.Parse()

	c := &cluster{start: time.Now(), ips: map[string]string{}, offline: map[string]bool{},
		backup: map[int]time.Duration{}, used: map[string]float64{}}
	for i := range *nodes {
		n := fmt.Sprintf("pve-%02d", i)
		c.nodes = append(c.nodes, n)
		c.ips[n] = "127.0.0.1"
		if *nodeNet != "" {
			c.ips[n] = fmt.Sprintf("%s.%d", *nodeNet, i+1)
		}
	}
	for i := range *guests {
		g := guest{vmid: 100 + i, kind: "lxc", node: c.nodes[i%*nodes], running: i < *adopt}
		if i%2 == 1 {
			g.kind = "qemu"
		}
		g.name = fmt.Sprintf("host-%03d", i)
		if !g.running {
			g.name = fmt.Sprintf("bench-stopped-%03d", i)
		}
		c.guests = append(c.guests, g)
	}

	cert, err := selfSigned()
	if err != nil {
		log.Fatal(err)
	}
	if *fpFile != "" {
		if err := os.WriteFile(*fpFile, []byte(proxmox.Fingerprint(cert.Certificate[0])+"\n"), 0o600); err != nil {
			log.Fatal(err)
		}
	}
	srv := &http.Server{Addr: *listen, Handler: c, ReadHeaderTimeout: 10 * time.Second,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}}
	if *control != "" {
		go func() {
			ctl := &http.Server{Addr: *control, Handler: http.HandlerFunc(c.change), ReadHeaderTimeout: 10 * time.Second}
			log.Fatal(ctl.ListenAndServe())
		}()
	}
	log.Printf("cluster of %d nodes and %d guests on https://%s", *nodes, *guests, *listen)
	log.Fatal(srv.ListenAndServeTLS("", ""))
}

func selfSigned() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "pvesim"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour),
		DNSNames: []string{"localhost"}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// seed gives each object its own, stable variation.
func seed(parts ...string) float64 {
	h := fnv.New64a()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
	}
	return float64(h.Sum64()%10000) / 10000
}

func (c *cluster) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "PVEAPIToken=") {
		http.Error(w, "authentication failure", http.StatusUnauthorized)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api2/json")
	c.mu.Lock()
	data, ok := c.answer(path, r.URL.Query().Get("content"))
	c.mu.Unlock()
	if !ok {
		http.Error(w, "no such path", http.StatusNotImplemented)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

func (c *cluster) answer(path, content string) (any, bool) {
	now := time.Now()
	switch path {
	case "/version":
		return map[string]string{"release": "9.0", "repoid": "pvesim", "version": "9.0.10"}, true
	case "/access/permissions":
		return map[string]map[string]int{"/": {"Sys.Audit": 1, "VM.Audit": 1, "Datastore.Audit": 1}}, true
	case "/cluster/status":
		out := []map[string]any{{"type": "cluster", "id": "cluster", "name": "bench", "nodes": len(c.nodes),
			"quorate": 1, "version": len(c.nodes)}}
		for i, n := range c.nodes {
			online := 1
			if c.offline[n] {
				online = 0
			}
			out = append(out, map[string]any{"type": "node", "id": "node/" + n, "name": n, "nodeid": i + 1,
				"ip": c.ips[n], "online": online})
		}
		return out, true
	case "/cluster/resources":
		return c.resources(now), true
	case "/cluster/backup-info/not-backed-up":
		var out []map[string]any
		for _, g := range c.guests {
			if !g.running {
				out = append(out, map[string]any{"type": g.kind, "vmid": g.vmid, "name": g.name})
			}
		}
		return out, true
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 4 || parts[0] != "nodes" {
		return nil, false
	}
	if parts[2] == "storage" && len(parts) == 5 && parts[4] == "content" && content == "backup" {
		return c.backups(parts[1], parts[3], now), true
	}
	vmid, err := strconv.Atoi(parts[3])
	if err != nil {
		return nil, false
	}
	var g *guest
	for i := range c.guests {
		if c.guests[i].vmid == vmid && c.guests[i].kind == parts[2] && c.guests[i].node == parts[1] {
			g = &c.guests[i]
		}
	}
	if g == nil {
		return nil, false
	}
	loopback := []map[string]any{{"name": "lo", "ip-addresses": []map[string]string{
		{"ip-address": "127.0.0.1", "ip-address-type": "inet"}}}}
	switch strings.Join(parts[4:], "/") {
	case "config":
		cfg := map[string]any{"name": g.name, "net0": "name=eth0,bridge=vmbr0,ip=dhcp"}
		if g.running {
			cfg["onboot"] = 1
		}
		if g.kind == "qemu" {
			cfg["agent"] = "1"
		}
		return cfg, true
	case "interfaces": // no address of its own: the benchmark's hosts already have theirs
		return loopback, g.kind == "lxc"
	case "agent/network-get-interfaces":
		return map[string]any{"result": loopback}, g.kind == "qemu"
	}
	return nil, false
}

// resources is /cluster/resources: usage moves slowly, counters grow.
func (c *cluster) resources(now time.Time) []map[string]any {
	t := float64(now.Unix())
	up := now.Sub(c.start).Seconds() + 86400
	level := func(s float64) float64 { return 0.5 + 0.3*math.Sin(t/600+s*6) }
	var out []map[string]any
	for _, n := range c.nodes {
		s := seed(n)
		if c.offline[n] { // as Proxmox VE shows a node it lost: offline, its storages unknown
			out = append(out, map[string]any{"id": "node/" + n, "type": "node", "node": n, "status": "offline"})
			for _, st := range []string{"local", "local-lvm", "nfs-backup"} {
				out = append(out, map[string]any{"id": "storage/" + n + "/" + st, "type": "storage", "node": n,
					"storage": st, "status": "unknown"})
			}
			continue
		}
		out = append(out, map[string]any{"id": "node/" + n, "type": "node", "node": n, "status": "online",
			"level": "", "cpu": level(s) / 2, "maxcpu": 32, "mem": math.Round(level(s) * 128e9), "maxmem": 128e9,
			"disk": math.Round(level(s) * 100e9), "maxdisk": 200e9, "uptime": up})
		for _, st := range []struct {
			name, content, plugin string
			shared                int
		}{{"local", "iso,vztmpl,backup", "dir", 0}, {"local-lvm", "images,rootdir", "lvmthin", 0},
			{"nfs-backup", "backup", "nfs", 1}} {
			used := level(seed(n, st.name)) / 2
			if u, ok := c.used[n+"/"+st.name]; ok {
				used = u
			}
			out = append(out, map[string]any{"id": "storage/" + n + "/" + st.name, "type": "storage", "node": n,
				"storage": st.name, "status": "available", "content": st.content, "plugintype": st.plugin,
				"shared": st.shared, "disk": math.Round(used * 2e12), "maxdisk": 2e12})
		}
	}
	for _, g := range c.guests {
		s := seed(g.name)
		r := map[string]any{"id": fmt.Sprintf("%s/%d", g.kind, g.vmid), "type": g.kind, "node": g.node,
			"vmid": g.vmid, "name": g.name, "template": 0, "maxcpu": 4, "maxmem": 8e9, "maxdisk": 64e9}
		if c.offline[g.node] {
			r["status"] = "unknown"
		} else if g.running {
			grow := (t - 1.7e9) * (1 + 50*s)
			r["status"], r["uptime"] = "running", up
			r["cpu"], r["mem"], r["disk"] = level(s)/4, math.Round(level(s)*8e9), math.Round(level(s)*32e9)
			r["netin"], r["netout"] = math.Floor(grow*1000), math.Floor(grow*400)
			r["diskread"], r["diskwrite"] = math.Floor(grow*2000), math.Floor(grow*3000)
		} else {
			r["status"] = "stopped"
			for _, k := range []string{"uptime", "cpu", "mem", "disk", "netin", "netout", "diskread", "diskwrite"} {
				r[k] = 0
			}
		}
		out = append(out, r)
	}
	return out
}

// backups lists a daily backup of the last week for each running guest on a backup storage: the
// shared one holds every node's, local holds its own node's.
func (c *cluster) backups(node, storage string, now time.Time) []map[string]any {
	if storage != "local" && storage != "nfs-backup" {
		return []map[string]any{}
	}
	day := now.Truncate(24 * time.Hour)
	var out []map[string]any
	for _, g := range c.guests {
		if !g.running || (storage == "local" && g.node != node) {
			continue
		}
		last := day
		if age, ok := c.backup[g.vmid]; ok {
			last = now.Add(-age)
		}
		for d := range 7 {
			out = append(out, map[string]any{"vmid": g.vmid, "ctime": last.Add(-time.Duration(d) * 24 * time.Hour).Unix(),
				"volid": fmt.Sprintf("%s:backup/vzdump-%s-%d-%d.vma.zst", storage, g.kind, g.vmid, d), "format": "vma.zst"})
		}
	}
	return out
}

// change applies one of the scenario changes listed at the top of this file.
func (c *cluster) change(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	c.mu.Lock()
	defer c.mu.Unlock()
	node := func(n string) bool { return c.ips[n] != "" }
	guest := func(name string) *guest {
		for i := range c.guests {
			if c.guests[i].name == name {
				return &c.guests[i]
			}
		}
		return nil
	}
	switch r.URL.Path {
	case "/migrate":
		g := guest(q.Get("guest"))
		if g == nil || !node(q.Get("node")) {
			http.Error(w, "no such guest or node", http.StatusNotFound)
			return
		}
		g.node = q.Get("node")
	case "/node":
		if !node(q.Get("name")) {
			http.Error(w, "no such node", http.StatusNotFound)
			return
		}
		c.offline[q.Get("name")] = q.Get("online") == "0"
	case "/backup":
		g := guest(q.Get("guest"))
		age, err := time.ParseDuration(q.Get("age"))
		if g == nil || err != nil {
			http.Error(w, "no such guest, or age is not a duration", http.StatusBadRequest)
			return
		}
		c.backup[g.vmid] = age
	case "/storage":
		used, err := strconv.ParseFloat(q.Get("used"), 64)
		if !node(q.Get("node")) || err != nil || used < 0 || used > 1 {
			http.Error(w, "no such node, or used is not between 0 and 1", http.StatusBadRequest)
			return
		}
		c.used[q.Get("node")+"/"+q.Get("name")] = used
	default:
		http.Error(w, "no such change", http.StatusNotFound)
		return
	}
	log.Printf("change: %s %s", r.URL.Path, r.URL.RawQuery)
	w.WriteHeader(http.StatusNoContent)
}
