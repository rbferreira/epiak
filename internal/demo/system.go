// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package demo

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/agentsrv"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/hostservices"
	"github.com/rbferreira/epiak/internal/portwatch"
	"github.com/rbferreira/epiak/internal/version"
)

// factSeries are the series spec 087's collectors send, as the agent of a Debian-family host would:
// the sources it could read, the updates its cache counts, whether a reboot is waiting, the clock,
// and that the last shutdown was clean. Values change only with the time (the age of the lists).
func (g *hostGen) factSeries(gauge func(string, func(*signals) float64, ...string), a *agentSpec, now time.Time) {
	for _, src := range []string{"taint", "reboot_required", "shutdown", "updates", "listeners", "firewall"} {
		gauge("epiak_system_source", func(*signals) float64 { return 1 }, "source", src, "state", "ok")
	}
	required := 0.0
	if a.rebootDays > 0 {
		required = 1
		since := float64(now.Add(-time.Duration(a.rebootDays * 24 * float64(time.Hour))).Unix())
		gauge("epiak_reboot_required_since_timestamp_seconds", func(*signals) float64 { return since })
	}
	gauge("epiak_reboot_required", func(*signals) float64 { return required })
	gauge("epiak_last_shutdown_clean", func(*signals) float64 { return 1 })
	gauge("node_vmstat_oom_kill", func(*signals) float64 { return 3 }) // kills long ago: none in the last day
	gauge("node_timex_sync_status", func(*signals) float64 { return 1 })
	gauge("epiak_updates_pending", func(*signals) float64 { return float64(a.updates) }, "kind", "all")
	gauge("epiak_updates_pending", func(*signals) float64 { return float64(a.security) }, "kind", "security")
	if a.security > 0 {
		since := float64(now.Add(-time.Duration(a.securityDays * 24 * float64(time.Hour))).Unix())
		gauge("epiak_updates_security_since_timestamp_seconds", func(*signals) float64 { return since })
	}
	// The package lists were refreshed at six in the morning, as a daily timer would.
	gauge("epiak_updates_lists_timestamp_seconds", func(s *signals) float64 {
		at := s.now.Truncate(24 * time.Hour).Add(6 * time.Hour)
		if at.After(s.now) {
			at = at.Add(-24 * time.Hour)
		}
		return float64(at.Unix())
	})
}

// listener is one socket of a host's report.
type listener struct {
	proto   string
	addr    string
	port    int
	process string
}

// portStep is one report of a host's listeners, and when the server received it: the first is the
// baseline, a later one adds ports (spec 087, part 2).
type portStep struct {
	ago       time.Duration
	listeners []listener
	// accept is the port an administrator accepted after this report.
	accept int
}

// hostPorts is the story of one host's ports, and its firewall.
type hostPorts struct {
	host     string
	steps    []portStep
	firewall []fwStep
}

// fwStep is one report of a host's firewall.
type fwStep struct {
	ago time.Duration
	r   agentproto.FirewallReport
}

func tcp(addr string, port int, process string) listener {
	return listener{proto: agentproto.ProtoTCP, addr: addr, port: port, process: process}
}

// both is a port bound to every address, IPv4 and IPv6, as a daemon that listens on "::" is.
func both(port int, process string) []listener {
	return []listener{tcp("0.0.0.0", port, process), tcp("::", port, process)}
}

func cat(parts ...[]listener) []listener {
	var out []listener
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// demoPorts is what each agent reports of its host's ports. docker1 is the one with a story: a
// port opened a while ago and accepted, and one opened hours ago by a container, which a connect
// from the server reaches and nobody accepted.
func demoPorts() []hostPorts {
	ufw := func(on bool, rules int) agentproto.FirewallReport {
		return agentproto.FirewallReport{Version: agentproto.PortReportVersion, Systemd: true,
			Services: []agentproto.FirewallService{{Name: agentproto.FirewallUFW, State: map[bool]string{true: "active", false: "inactive"}[on], Enabled: &on}},
			Files:    []agentproto.FirewallFile{{Path: "/etc/ufw/user.rules", Hash: "5c1e0a4f9b7d2e63", Rules: rules}}}
	}
	nft := agentproto.FirewallReport{Version: agentproto.PortReportVersion, Systemd: true,
		Services: []agentproto.FirewallService{{Name: agentproto.FirewallNFT, State: "active"}},
		Files:    []agentproto.FirewallFile{{Path: "/etc/nftables.conf", Hash: "a93d4c0e17b852f6", Rules: 18}}}
	none := agentproto.FirewallReport{Version: agentproto.PortReportVersion, Systemd: true}
	day := 24 * time.Hour
	return []hostPorts{
		{host: "docker1", firewall: []fwStep{{14 * day, ufw(true, 12)}},
			steps: []portStep{
				{ago: 14 * day, listeners: cat(both(22, "sshd"), both(80, "docker-proxy"), both(443, "docker-proxy"),
					[]listener{tcp("127.0.0.1", 5432, "docker-proxy")})},
				{ago: 5 * day, listeners: cat(both(22, "sshd"), both(80, "docker-proxy"), both(443, "docker-proxy"),
					[]listener{tcp("127.0.0.1", 5432, "docker-proxy")}, both(9100, "node_exporter")), accept: 9100},
				{ago: 5 * time.Hour, listeners: cat(both(22, "sshd"), both(80, "docker-proxy"), both(443, "docker-proxy"),
					[]listener{tcp("127.0.0.1", 5432, "docker-proxy")}, both(9100, "node_exporter"), both(8080, "docker-proxy"))},
			}},
		{host: "web1", firewall: []fwStep{{14 * day, ufw(false, 0)}},
			steps: []portStep{{ago: 14 * day, listeners: cat(both(22, "sshd"), both(80, "nginx"), both(443, "nginx"), []listener{tcp("127.0.0.1", 9000, "php-fpm")})}}},
		{host: "git1", firewall: []fwStep{{14 * day, none}},
			steps: []portStep{{ago: 14 * day, listeners: cat(both(22, "sshd"), both(3000, "docker-proxy"), []listener{tcp("127.0.0.1", 5432, "docker-proxy")})}}},
		{host: "offsite1", firewall: []fwStep{{14 * day, nft}},
			steps: []portStep{{ago: 14 * day, listeners: cat(both(22, "sshd"), both(443, "caddy"),
				[]listener{{proto: agentproto.ProtoUDP, addr: "0.0.0.0", port: 51820, process: "wireguard"}})}}},
	}
}

// exposed is the port of the demo that a connect from the server reaches and nobody accepted.
const exposedPort = 8080

// Dial answers the watcher's connect for the demo (spec 087, FR-021): nothing leaves the machine. A
// port answers when the host listens on it for other machines: the ports of the baseline, and the one
// a container published past the firewall.
func (d *Demo) Dial(_ context.Context, address string, port int) bool {
	for _, h := range d.Scenario.hosts {
		if h.address != address {
			continue
		}
		for _, p := range demoPorts() {
			if p.host != h.name {
				continue
			}
			last := p.steps[len(p.steps)-1].listeners
			for _, l := range last {
				if l.port == port && l.proto == agentproto.ProtoTCP && l.addr != "127.0.0.1" {
					return true
				}
			}
		}
	}
	return false
}

// seedPorts sends each host's reports at the moments they were received: through the stores the
// server's agent service calls, with a clock set to each moment, so the first report is the
// baseline, a later port is "new", and the events they raise are the ones the product raises.
func (d *Demo) seedPorts(ctx context.Context, database *db.DB, log *slog.Logger) error {
	sc := d.Scenario
	for _, hp := range demoPorts() {
		type step struct {
			at   time.Time
			l    *portStep
			f    *fwStep
			rank int
		}
		var steps []step
		for i := range hp.steps {
			steps = append(steps, step{at: sc.Now.Add(-hp.steps[i].ago), l: &hp.steps[i]})
		}
		for i := range hp.firewall {
			steps = append(steps, step{at: sc.Now.Add(-hp.firewall[i].ago), f: &hp.firewall[i], rank: 1})
		}
		// The oldest first; at one moment, listeners before the firewall.
		for i := range steps {
			for j := i + 1; j < len(steps); j++ {
				if steps[j].at.Before(steps[i].at) || steps[j].at.Equal(steps[i].at) && steps[j].rank < steps[i].rank {
					steps[i], steps[j] = steps[j], steps[i]
				}
			}
		}
		for _, s := range steps {
			start := s.at
			if start.Before(sc.Start) { // a short history: the baseline is its first minute
				start = sc.Start.Add(time.Hour)
			}
			clk := clock.NewFake(start)
			svc := agentsrv.New(agentsrv.Config{DB: database, Clock: clk, Log: log, Version: version.Version})
			st := &portwatch.Store{DB: database, Clock: clk, Events: svc, Log: log}
			if s.l != nil {
				r := &agentproto.ListenerReport{Version: agentproto.PortReportVersion, At: start}
				for _, l := range s.l.listeners {
					r.Listeners = append(r.Listeners, agentproto.Listener{Proto: l.proto, Addr: l.addr, Port: l.port, Process: l.process})
				}
				if err := st.SaveListeners(ctx, hp.host, r); err != nil {
					return fmt.Errorf("demo: listeners of %s: %w", hp.host, err)
				}
				if s.l.accept != 0 {
					clk.Advance(3 * time.Hour)
					if _, err := st.SetAccepted(ctx, hp.host, agentproto.ProtoTCP, s.l.accept, "admin", true); err != nil {
						return fmt.Errorf("demo: accepting %d on %s: %w", s.l.accept, hp.host, err)
					}
				}
				continue
			}
			r := s.f.r
			r.At = start
			if err := st.SaveFirewall(ctx, hp.host, &r); err != nil {
				return fmt.Errorf("demo: firewall of %s: %w", hp.host, err)
			}
		}
	}
	return nil
}

// demoServices is what each agent reports of its host's services (spec 118): a short list a
// Debian-family host has, one of them started by a timer, none failed.
func demoServices() map[string][]agentproto.Service {
	on := func(units ...string) []agentproto.Service {
		out := []agentproto.Service{{Unit: "logrotate.service", State: "inactive", Scheduled: true}}
		for _, u := range append([]string{"cron.service", "ssh.service", "systemd-journald.service", "systemd-timesyncd.service"}, units...) {
			out = append(out, agentproto.Service{Unit: u, State: "active"})
		}
		return out
	}
	return map[string][]agentproto.Service{
		"docker1":  on("containerd.service", "docker.service"),
		"web1":     on("nginx.service", "php8.3-fpm.service"),
		"git1":     on("containerd.service", "docker.service"),
		"offsite1": on("caddy.service", "wg-quick@wg0.service"),
	}
}

// seedServices stores each host's list as the server received it a minute ago.
func (d *Demo) seedServices(ctx context.Context, database *db.DB) error {
	st := &hostservices.Store{DB: database, Clock: clock.NewFake(d.Scenario.Now.Add(-time.Minute))}
	for host, list := range demoServices() {
		r := &agentproto.ServiceReport{Version: agentproto.ServiceReportVersion, At: d.Scenario.Now.Add(-time.Minute), Services: list}
		if err := st.Save(ctx, host, r); err != nil {
			return fmt.Errorf("demo: services of %s: %w", host, err)
		}
	}
	return nil
}
