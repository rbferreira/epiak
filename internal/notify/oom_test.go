// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/oomwhere"
)

// Issue #329: a kill inside a guest that reached its own limit is not "the host ran out of memory",
// and a count is "8 times", never "8.00".
func TestOutOfMemoryNamesTheLimitThatWasHit(t *testing.T) {
	cg := func(kind, ref, name, proc string) oomwhere.Kill {
		return oomwhere.Kill{Scope: oomwhere.ScopeCgroup, Kind: kind, Ref: ref, Name: name, Process: proc}
	}
	host := oomwhere.Kill{Scope: oomwhere.ScopeHost, Process: "java"}
	many := func(n int, k oomwhere.Kill) []oomwhere.Kill {
		out := make([]oomwhere.Kill, n)
		for i := range out {
			out[i] = k
		}
		return out
	}
	for _, tc := range []struct {
		name, code, value  string
		kills              []oomwhere.Kill
		en, pt             string // first line, then the reason
		enReason, ptReason string
	}{
		{"a guest on a Proxmox host", "linux_oom_kill_many", "8.00", many(8, cg("lxc", "117", "notes", "notes-server")),
			"🔴 The container notes on the host pve9 reached its own memory limit again and again",
			"🔴 O contêiner notes no host pve9 atingiu o próprio limite de memória várias vezes",
			"the kernel stopped notes-server 8 times in the last 30 minutes; the limit belongs to the container, not to the host",
			"o kernel encerrou notes-server 8 vezes nos últimos 30 minutos; o limite é do contêiner, não do host"},
		{"a guest Epiak does not know", "linux_oom_kill", "1.00", many(1, cg("lxc", "117", "", "notes-server")),
			"🟡 The container 117 on the host pve9 reached its own memory limit",
			"🟡 O contêiner 117 no host pve9 atingiu o próprio limite de memória",
			"the kernel stopped notes-server 1 time in the last 30 minutes; the limit belongs to the container, not to the host",
			"o kernel encerrou notes-server 1 vez nos últimos 30 minutos; o limite é do contêiner, não do host"},
		{"a Docker container, named as a person names it", "linux_oom_kill", "2.00", many(2, cg("container", "3f2a1b9c0d4e", "jc8wo4cwg4ks", "node")),
			"🟡 The container blog on the host pve9 reached its own memory limit",
			"🟡 O contêiner blog no host pve9 atingiu o próprio limite de memória",
			"the kernel stopped node 2 times in the last 30 minutes; the limit belongs to the container, not to the host",
			"o kernel encerrou node 2 vezes nos últimos 30 minutos; o limite é do contêiner, não do host"},
		{"a service", "linux_oom_kill", "1.00", many(1, cg("service", "foo.service", "", "foo-worker")),
			"🟡 The foo service on the host pve9 reached its own memory limit",
			"🟡 O serviço foo do host pve9 atingiu o próprio limite de memória",
			"the kernel stopped foo-worker 1 time in the last 30 minutes; the limit belongs to the service, not to the host",
			"o kernel encerrou foo-worker 1 vez nos últimos 30 minutos; o limite é do serviço, não do host"},
		{"the whole machine", "linux_oom_kill", "3.00", many(3, host),
			"🟡 The host pve9 ran out of memory",
			"🟡 O host pve9 ficou sem memória",
			"the kernel stopped java 3 times in the last 30 minutes",
			"o kernel encerrou java 3 vezes nos últimos 30 minutos"},
		{"the machine outweighs a group", "linux_oom_kill_many", "4.00", append(many(3, cg("lxc", "117", "notes", "a")), host),
			"🔴 The host pve9 ran out of memory again and again",
			"🔴 O host pve9 ficou sem memória várias vezes",
			"the kernel stopped java 4 times in the last 30 minutes",
			"o kernel encerrou java 4 vezes nos últimos 30 minutos"},
		{"several programs in a group, the kernel gave no place", "linux_oom_kill", "2.00", []oomwhere.Kill{cg("", "", "", "a"), cg("", "", "", "b")},
			"🟡 A container or service on the host pve9 reached its own memory limit",
			"🟡 Um contêiner ou serviço do host pve9 atingiu o próprio limite de memória",
			"the kernel stopped several programs 2 times in the last 30 minutes; the limit belongs to that group of programs, not to the host",
			"o kernel encerrou vários program" + "as 2 vezes nos últimos 30 minutos; o limite é desse grupo de program" + "as, não do host"},
		{"no kill read: the generic words, with a whole count", "linux_oom_kill", "8.00", nil,
			"🟡 The kernel of the host pve9 stopped programs for lack of memory",
			"🟡 O kernel do host pve9 encerrou program" + "as por falta de memória",
			"programs were stopped for lack of memory 8 times in the last 30 minutes",
			"program" + "as foram encerrados por falta de memória 8 vezes nos últimos 30 minutos"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := renderer(t, "")
			r.ContainerTitle = func(host, name string) string {
				if name == "jc8wo4cwg4ks" {
					return "blog"
				}
				return ""
			}
			r.OOMKills = func(h string, from, to time.Time) []oomwhere.Kill {
				if h != "pve9" || !from.Before(opened) {
					t.Errorf("asked for %s from %s", h, from)
				}
				return tc.kills
			}
			sev := inventory.Medium
			if tc.code == "linux_oom_kill_many" {
				sev = inventory.Critical
			}
			s := incident.Snapshot{ID: 7, Root: "threshold:5/pve9", RootName: "@" + tc.code + "|pve9", Severity: sev,
				Reason: "@threshold|" + tc.value + "||>|0|" + tc.code, OpenedAt: opened}
			for lang, want := range map[string][2]string{"en": {tc.en, tc.enReason}, "pt-BR": {tc.pt, tc.ptReason}} {
				text := Render(r.Catalog.Message(lang, "notify_tpl_opened", nil), r.Vars(lang, s, opened))
				lines := strings.Split(text, "\n")
				if lines[0] != want[0] || lines[1] != want[1] {
					t.Errorf("%s:\n got %q\n and %q\nwant %q\n and %q", lang, lines[0], lines[1], want[0], want[1])
				}
				if strings.Contains(text, ".00") || strings.Contains(text, ",00") {
					t.Errorf("%s: a count with decimals: %q", lang, text)
				}
			}
		})
	}
}

// A container's kill count reads as a whole number too.
func TestContainerKillCountIsWhole(t *testing.T) {
	r := renderer(t, "")
	got := r.Reason("pt-BR", "@threshold|2.00||>|0|linux_container_oom_killed")
	if got != "encerrado 2 vezes nos últimos 15 minutos" {
		t.Errorf("%q", got)
	}
	if got := r.Reason("en", "@threshold|1.00||>|0|linux_container_oom_killed"); got != "stopped 1 time in the last 15 minutes" {
		t.Errorf("%q", got)
	}
}

// An incident's sentence is about the kills that raised it, open or closed alike: the window the
// kills are read in ends shortly after it opened, and it is read once for title and reason.
func TestOutOfMemoryWindowIsBoundedToTheOpening(t *testing.T) {
	r := renderer(t, "")
	calls := 0
	var from, to time.Time
	r.OOMKills = func(_ string, f, e time.Time) []oomwhere.Kill {
		calls++
		from, to = f, e
		return nil
	}
	s := incident.Snapshot{ID: 7, Root: "threshold:5/pve9", RootName: "@linux_oom_kill|pve9", Severity: inventory.Medium,
		Reason: "@threshold|1.00||>|0|linux_oom_kill", OpenedAt: opened} // still open, no ResolvedAt
	r.Vars("en", s, opened.Add(8*time.Hour))
	if calls != 1 {
		t.Errorf("read %d times for one title and one reason", calls)
	}
	if !from.Equal(opened.Add(-35*time.Minute)) || !to.Equal(opened.Add(5*time.Minute)) {
		t.Errorf("window %s to %s", from, to)
	}
	end := opened.Add(time.Hour)
	s.ResolvedAt = &end
	r.Vars("en", s, end)
	if !to.Equal(opened.Add(5 * time.Minute)) {
		t.Errorf("closed: window ends %s", to)
	}
}

// Names from the kernel log are free text (a process names itself): they get the escaping the
// Coolify names get, and are plain text where that is what a channel carries.
func TestKernelLogNamesAreNotMarkup(t *testing.T) {
	r := renderer(t, "https://epiak.example.com")
	r.OOMKills = func(string, time.Time, time.Time) []oomwhere.Kill {
		return []oomwhere.Kill{{Scope: oomwhere.ScopeCgroup, Kind: oomwhere.KindOther, Ref: "[a](b)*_", Process: "<b>x&y"}}
	}
	s := incident.Snapshot{ID: 42, Root: "threshold:5/pve9", RootName: "@linux_oom_kill|pve9", Severity: inventory.Medium,
		Reason: "@threshold|1.00||>|0|linux_oom_kill", OpenedAt: opened}
	text := Render(r.Catalog.Message("en", "notify_tpl_opened", nil), r.Vars("en", s, opened))
	if !strings.HasPrefix(text, "🟡 [a](b)*_ on the host pve9 reached its own memory limit\nthe kernel stopped <b>x&y 1 time") {
		t.Fatalf("plain text, as it is: %q", text)
	}
	if h := htmlBody(text); strings.Contains(h, "<b>x") || !strings.Contains(h, "&lt;b&gt;x&amp;y") {
		t.Errorf("html: %s", h)
	}
	if sl := slackEscape(text); strings.Contains(sl, "<b>") || !strings.Contains(sl, "&lt;b&gt;x&amp;y") {
		t.Errorf("slack: %q", sl)
	}
	embed := discordPayload(text, 0, "https://epiak.example.com/incidents/42")["embeds"].([]any)[0].(map[string]any)
	if title := embed["title"].(string); !strings.Contains(title, `\[a\]\(b\)\*\_`) {
		t.Errorf("discord title: %q", title)
	}
	if d := embed["description"].(string); strings.Contains(d, "<b>x") {
		t.Errorf("discord description: %q", d) // no raw "<b>": Discord does not read HTML, and its markdown characters are escaped
	}
}
