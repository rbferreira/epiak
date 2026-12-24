// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
)

// Spec 099, review: names are free text, so no channel may read them as markup; every key the
// renderer builds exists in both catalogs; no line ends dangling; codes are said in words.

func TestFreeTextNamesAreNotMarkup(t *testing.T) {
	r := renderer(t, "https://epiak.example.com")
	r.ContainerTitle = func(host, name string) string { return "blog_*[prod] <b>x & y" }
	s := incident.Snapshot{ID: 42, Root: "threshold:9/x", RootName: "@linux_container_exited|docker1|jc8wo4cwg4ks", Severity: inventory.High,
		Reason: "@threshold|137|||0|linux_container_exited", OpenedAt: time.Date(2026, 12, 1, 19, 20, 0, 0, time.UTC)}
	text := Render(r.Catalog.Message("en", "notify_tpl_opened", nil), r.Vars("en", s, s.OpenedAt))
	if !strings.HasPrefix(text, "🟠 The container blog_*[prod] <b>x & y on the host docker1 stopped by itself") {
		t.Fatalf("text: %q", text)
	}
	// Telegram (no parse mode), ntfy (no markdown) and webhooks (JSON) carry the text as it is.
	// The e-mail's HTML part escapes it.
	if h := htmlBody(text); strings.Contains(h, "<b>x") || !strings.Contains(h, "&lt;b&gt;x &amp; y") {
		t.Errorf("html: %s", h)
	}
	// Slack: no tag, no emphasis from the name's characters, and the link still a link.
	sl := slackEscape(text)
	if strings.Contains(sl, "<b>") || strings.Contains(sl, "_*") || !strings.Contains(sl, "https://epiak.example.com/incidents/42") {
		t.Errorf("slack: %q", sl)
	}
	// Discord: every markdown character of the name escaped, in the title and the description.
	p := discordPayload(text, 0, "https://epiak.example.com/incidents/42")
	embed := p["embeds"].([]any)[0].(map[string]any)
	if title := embed["title"].(string); !strings.Contains(title, `blog\_\*\[prod\]`) {
		t.Errorf("discord title: %q", title)
	}
	if d := embed["description"].(string); !strings.Contains(d, "https://epiak.example.com/incidents/42") || strings.Contains(d, `\/`) {
		t.Errorf("discord description: %q", d)
	}
}

// The resource's name everywhere a container is named, the affected list included.
func TestContainerTitlesOnEveryName(t *testing.T) {
	r := renderer(t, "")
	r.ContainerTitle = func(host, name string) string {
		if name == "jc8wo4cwg4ks" {
			return "blog"
		}
		return ""
	}
	codes := []string{"container", "linux_container_exited", "linux_container_image_changed", "linux_container_oom_killed",
		"linux_container_restart_loop", "linux_container_unhealthy"}
	for _, c := range codes {
		for _, lang := range []string{"en", "pt-BR"} {
			if got := r.Name(lang, "@"+c+"|docker1|jc8wo4cwg4ks"); strings.Contains(got, "jc8wo4cwg4ks") || !strings.Contains(got, "blog") {
				t.Errorf("%s %s: %q", c, lang, got)
			}
		}
	}
	s := snapshot("docker1", 0)
	s.Impacted = []incident.Impact{{Object: "container:docker1/jc8wo4cwg4ks", Name: "@container|docker1|jc8wo4cwg4ks"}}
	s.ImpactedCount = 1
	if got := r.Vars("en", s, s.OpenedAt)["impacted_list"]; got != "Also affected: blog on the host docker1" {
		t.Errorf("affected: %q", got)
	}
}

func TestCodesInWords(t *testing.T) {
	r := renderer(t, "")
	for _, c := range []struct{ lang, coded, want string }{
		{"en", "@linux_kernel_fault|web1|oops", "The kernel of the host web1 reported an internal error (oops)"},
		{"pt-BR", "@linux_kernel_fault|web1|soft_lockup", "O kernel do host web1 registrou uma CPU que travou por um tempo"},
		{"en", "@unifi_port_errors|switch-1|Port 7", "Port 7 of the device switch-1 has errors"},
		{"pt-BR", "@unifi_port_flapping|switch-1|Port 7", "A porta 7 do dispositivo switch-1 cai e volta sem parar"},
		{"pt-BR", "@unifi_port_errors|switch-1|Uplink NAS", "A porta Uplink NAS do dispositivo switch-1 tem erros"},
		{"en", "@linux_unit_failed|web1|chronyd.service", "The chronyd service failed on the host web1"},
		{"pt-BR", "@linux_unit_failed|web1|chronyd", "O serviço chronyd falhou no host web1"},
		{"en", "@linux_task_failed|web1|backup.service", "The scheduled task backup failed on the host web1"},
		{"pt-BR", "@linux_task_failed|web1|backup.service", "A tarefa agendada backup falhou no host web1"},
	} {
		if got := r.Name(c.lang, c.coded); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.lang, c.coded, got, c.want)
		}
	}
	for _, c := range []struct{ lang, coded, want string }{
		{"pt-BR", "@threshold|137|||0|linux_container_exited", "foi encerrado à força, geralmente por falta de memória ou uma parada forçada (código 137); ninguém pediu que parasse"},
		{"en", "@threshold|42|||0|linux_container_exited", "stopped with an error (code 42); nobody asked it to stop"},
		{"pt-BR", "@coolify_status|exited", "o Coolify informa o estado parado depois de ter rodado; se foi de propósito, marque o host como Sob demanda ou coloque-o em manutenção"},
		{"pt-BR", "@coolify_status|running:unhealthy", "o Coolify informa o estado rodando, com o healthcheck falhando depois de ter rodado; se foi de propósito, marque o host como Sob demanda ou coloque-o em manutenção"},
		{"en", "@threshold|4.2", "now 4.2 · limit {4}"}, // a short coded reason: no "<nil>"
	} {
		if got := r.Reason(c.lang, c.coded); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.lang, c.coded, got, c.want)
		}
	}
}

// A package threshold's empty {event} leaves no separator behind, in any first line.
func TestNoDanglingSeparator(t *testing.T) {
	r := renderer(t, "")
	s := incident.Snapshot{ID: 7, Root: "threshold:3/abc", RootName: "@linux_memory_available|web1", Severity: inventory.High,
		Reason: "@threshold|4.2|percent|<|5|linux_memory_available", OpenedAt: time.Date(2026, 12, 1, 19, 20, 0, 0, time.UTC), Changes: 5}
	for _, lang := range []string{"en", "pt-BR"} {
		for _, ev := range []string{incident.EventOpened, incident.EventReminder, incident.EventUnstable, incident.EventStillDown} {
			first, _, _ := strings.Cut(Render(r.Catalog.Message(lang, "notify_tpl_"+ev, nil), r.Vars(lang, s, s.OpenedAt.Add(time.Hour))), "\n")
			if strings.HasSuffix(first, ":") || strings.HasSuffix(first, "·") || strings.Contains(first, "  ") || strings.Contains(first, "· ·") {
				t.Errorf("%s %s: %q", lang, ev, first)
			}
		}
	}
}

// Every key the renderer builds from a value exists in both catalogs: a missing one would print its
// own name into a notification.
func TestBuiltKeysExist(t *testing.T) {
	c := catalog(t)
	var keys []string
	for _, k := range []string{"noted", "merged", "on_demand", "on_demand_by", "disabled", "disabled_by", "maintenance", "removed", "removed_by",
		"gone", "limit_off", "no_data", "no_data_plain"} {
		keys = append(keys, "notify_closing_"+k)
	}
	for _, v := range []string{"service_stopped", "rules_removed", "file_gone"} {
		keys = append(keys, "notify_firewall_"+v)
	}
	for _, v := range []string{"oops", "warning", "soft_lockup", "machine_check", "bad_page"} {
		keys = append(keys, "notify_kernel_fault_"+v)
	}
	keys = append(keys, "notify_outcome_resolved", "notify_outcome_closed", "notify_unifi_port")
	for _, k := range keys {
		for _, lang := range []string{"en", "pt-BR"} {
			if got := c.Message(lang, k, nil); got == k || got == "" {
				t.Errorf("%s lacks %s", lang, k)
			}
		}
	}
}

// Issue 832: a closing that is about the host names what closed, one incident or the several the
// same event closed, in one message.
func TestHostClosingNamesWhatClosed(t *testing.T) {
	r := renderer(t, "")
	s := snapshot("win11", 0)
	s.Root, s.RootName = "threshold:36/a", "@linux_port_exposed|win11|tcp|1984"
	at, res := s.OpenedAt.Add(time.Hour), incident.OnDemand
	s.ResolvedAt, s.Resolution = &at, &res
	one := "✅ O host win11 é Sob demanda e foi desligado\nCom isso, o incidente \"porta nova tcp/1984\" foi encerrado após 1 h."
	if got := Render(r.Catalog.Message("pt-BR", "notify_tpl_resolved", nil), r.Vars("pt-BR", s, at)); got != one {
		t.Errorf("one: %q", got)
	}
	for _, n := range []string{"5000", "8554", "8555", "8971"} {
		s.EndWith = append(s.EndWith, incident.Peer{Root: "threshold:36/" + n, RootName: "@linux_port_exposed|win11|tcp|" + n})
	}
	five := "✅ The host win11 is On demand and was switched off\nWith that, 5 incidents were closed: new port tcp/1984, new port tcp/5000, new port tcp/8554, new port tcp/8555 and new port tcp/8971."
	if got := Render(r.Catalog.Message("en", "notify_tpl_resolved", nil), r.Vars("en", s, at)); got != five {
		t.Errorf("five: %q", got)
	}
	// The same in Portuguese, by its end: the list and its last "e".
	if got := Render(r.Catalog.Message("pt-BR", "notify_tpl_resolved", nil), r.Vars("pt-BR", s, at)); !strings.HasSuffix(got, "foram encerrados: porta nova tcp/1984, porta nova tcp/5000, porta nova tcp/8554, porta nova tcp/8555 e porta nova tcp/8971.") {
		t.Errorf("five, pt-BR: %q", got)
	}
	s.EndWith = append(s.EndWith, incident.Peer{Root: "host:win11", RootName: "win11"})
	six := "✅ The host win11 is On demand and was switched off\nWith that, 6 incidents were closed: new port tcp/1984, new port tcp/5000, new port tcp/8554, new port tcp/8555, new port tcp/8971 and 1 more."
	if got := Render(r.Catalog.Message("en", "notify_tpl_resolved", nil), r.Vars("en", s, at)); got != six {
		t.Errorf("six: %q", got)
	}
}

// Closed, not resolved, when it did not come back.
func TestResolvedOrClosed(t *testing.T) {
	r := renderer(t, "")
	s := snapshot("app-vm", 0)
	at := s.OpenedAt.Add(time.Hour)
	for _, c := range []struct{ res, lang, want string }{
		{incident.Recovered, "en", "✅ The host app-vm answers again\nThe incident was closed after 1 h."},
		{incident.OnDemand, "pt-BR", "✅ O host app-vm é Sob demanda e foi desligado\nO incidente foi encerrado após 1 h."},
		{incident.Noted, "en", "✅ Only an informative record: there is nothing to resolve."},
	} {
		s.ResolvedAt, s.Resolution = &at, &c.res
		got := Render(r.Catalog.Message(c.lang, "notify_tpl_resolved", nil), r.Vars(c.lang, s, at))
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%s %s: %q, want %q", c.res, c.lang, got, c.want)
		}
	}
}

// A failed service that started again reads as recovered, in the same plain shape as every
// condition title (issue 326).
func TestAFailedServiceThatCameBack(t *testing.T) {
	r := renderer(t, "")
	s := snapshot("x", 0)
	s.Root, s.RootName = "threshold:3/abc", "@linux_unit_failed|web1|chronyd.service"
	at := s.OpenedAt.Add(6 * time.Minute)
	res := incident.Recovered
	s.ResolvedAt, s.Resolution = &at, &res
	for lang, want := range map[string]string{
		"en":    "✅ The chronyd service runs again on the host web1",
		"pt-BR": "✅ O serviço chronyd voltou a rodar no host web1",
	} {
		got, _, _ := strings.Cut(Render(r.Catalog.Message(lang, "notify_tpl_resolved", nil), r.Vars(lang, s, at)), "\n")
		if got != want {
			t.Errorf("%s: %q, want %q", lang, got, want)
		}
	}
}

// MESSAGES.md, rule 2: "·" joins loose facts only, so no title, closing or recovery sentence
// carries it, in either language.
func TestNoSentenceIsGluedWithADot(t *testing.T) {
	c := catalog(t)
	for _, lang := range []string{"en", "pt-BR"} {
		for _, k := range c.Codes() {
			for _, prefix := range []string{"notify_name_", "notify_title_", "notify_back_", "notify_closing_", "notify_closed", "notify_subject_", "notify_oom_title_"} {
				if strings.HasPrefix(k, prefix) && strings.Contains(c.Message(lang, k, nil), " · ") {
					t.Errorf("%s %s: %q", lang, k, c.Message(lang, k, nil))
				}
			}
		}
	}
}

// #429: a closing names what a limit watches as a person says it, by kind and name, with the
// contractions Portuguese makes ("do serviço", "das atualizações"); never "this limit".
func TestClosingNamesWhatTheLimitWatches(t *testing.T) {
	r := renderer(t, "")
	at := time.Date(2026, 12, 9, 20, 56, 0, 0, time.UTC)
	unit := "@linux_unit_failed|nas1|backup-sync.service"
	for _, c := range []struct{ name, res, lang, want string }{
		{unit, incident.NoData, "pt-BR", "O Epiak parou de receber os dados do serviço backup-sync no host nas1, mas o host continua respond" + "endo. Sem esses dados, não é possível saber se o problema foi resolvido"},
		{unit, incident.Removed, "pt-BR", "O Epiak não monitora mais o serviço backup-sync no host nas1"},
		{unit, incident.Recovered, "pt-BR", "O serviço backup-sync voltou a rodar no host nas1"},
		{"@linux_security_updates|web1", incident.NoData, "pt-BR", "O Epiak parou de receber os dados das atualizações de segurança do host web1, mas o host continua respond" + "endo. Sem esses dados, não é possível saber se o problema foi resolvido"},
		{"@linux_filesystem_used|web1|/var", incident.NoData, "en", "Epiak stopped receiving data for the disk /var of the host web1, while the host still answers. Without this data, it is not possible to tell whether the problem was resolved"},
		{"@some_plugin_limit|web1", incident.Removed, "pt-BR", "O Epiak não monitora mais o alerta “@some_plugin_limit|web1”"},
	} {
		res := c.res
		s := incident.Snapshot{Root: "threshold:6/abc", RootName: c.name, ResolvedAt: &at, Resolution: &res}
		if got, _ := r.Closing(c.lang, s); got != c.want {
			t.Errorf("%s %s %s:\n got  %q\n want %q", c.name, c.res, c.lang, got, c.want)
		}
	}
}

// Review of spec 099: a template written before {closing} existed still says why an incident closed
// without coming back; only a recovery may say resolved.
func TestOldTemplateSaysWhy(t *testing.T) {
	r := renderer(t, "")
	open := incident.Snapshot{ID: 7, Root: "host:web1", RootName: "web1", Severity: inventory.Critical, Reason: "@ping_no_reply",
		OpenedAt: time.Date(2026, 12, 1, 19, 20, 0, 0, time.UTC)}
	for _, c := range []struct{ res, by, want string }{
		{incident.Disabled, "alex", "web1: alex disabled the host web1."},
		{incident.OnDemand, "", "web1: The host web1 is On demand and was switched off."},
		{incident.Removed, "alex", "web1: alex removed the host web1."},
		{incident.NoData, "", "web1: Epiak stopped receiving data for the host web1, while the host still answers. Without this data, it is not possible to tell whether the problem was resolved."},
		{incident.InMaintenance, "", "web1: The host web1 went into maintenance."},
		{incident.Noted, "", "web1: Only an informative record: there is nothing to resolve."},
		{incident.Recovered, "", "web1:"},
	} {
		s := open
		at := s.OpenedAt.Add(2 * time.Hour)
		res := c.res
		s.ResolvedAt, s.Resolution, s.EndBy = &at, &res, c.by
		if c.res == incident.Removed {
			s.EndRemovedHost = "web1"
		}
		// A template of before: the first line names it, the second line says why.
		_, got, _ := strings.Cut(Render("✅ {target} resolved\n{summary}", r.Vars("en", s, at)), "\n")
		if want := strings.TrimPrefix(strings.TrimPrefix(c.want, "web1:"), " "); got != want {
			t.Errorf("%s: %q, want %q", c.res, got, want)
		}
	}
	// An open incident has no closing to tell.
	if v := r.Vars("en", open, open.OpenedAt.Add(time.Hour)); v["closing"] != "" || v["closed_after"] != "" {
		t.Errorf("open: closing %q, closed_after %q", v["closing"], v["closed_after"])
	}
}

func TestReviewWords(t *testing.T) {
	r := renderer(t, "")
	// A removed host closes everything of it naming who; a removed container that is gone has no id.
	at := time.Date(2026, 12, 1, 21, 0, 0, 0, time.UTC)
	res := incident.Removed
	s := incident.Snapshot{Root: "container:docker1/blog", RootName: "@container|docker1|blog", ResolvedAt: &at, Resolution: &res, EndBy: "alex", EndRemovedHost: "docker1"}
	if what, _ := r.Closing("pt-BR", s); what != "alex removeu o host docker1" {
		t.Errorf("removed host: %q", what)
	}
	r.ContainerTitle = func(string, string) string { return "" }
	p := incident.Snapshot{Root: "threshold:9/x", RootName: "@linux_container_restart_loop|docker1|x0wk4c0ocgg4abc123"}
	if got := r.Part("pt-BR", p); got != "contêiner sem nome reiniciando repetidamente" {
		t.Errorf("part of a gone resource: %q", got)
	}
	p.RootName = "@linux_container_restart_loop|docker1|traefik"
	if got := r.Part("pt-BR", p); got != "contêiner traefik reiniciando repetidamente" {
		t.Errorf("part of a named container: %q", got)
	}
	// A check's host comes from the engine, not from a name with a slash in it.
	r.HostOf = func(key string) (string, bool) { return "", key == "check:5" }
	c := incident.Snapshot{Root: "check:5", RootName: "api/v1 health"}
	if got := r.Situation("en", c); got != "The api/v1 health check is failing" {
		t.Errorf("a check of its own: %q", got)
	}
	r.HostOf = func(key string) (string, bool) { return "git1", key == "check:6" }
	c = incident.Snapshot{Root: "check:6", RootName: "git1/http"}
	if got := r.Situation("pt-BR", c); got != "A checagem http de git1 está falhando" {
		t.Errorf("a check of a host: %q", got)
	}
	// The earliest placeholder in the line is the one the cut keeps.
	if got := cutAfterTarget("{severity_marker} {title} · {target}"); got != "{severity_marker} {title}" {
		t.Errorf("cut: %q", got)
	}
	if got := joinSentences("O host web1 voltou a responder!", "O incidente foi encerrado."); got != "O host web1 voltou a responder! O incidente foi encerrado." {
		t.Errorf("join: %q", got)
	}
}

// A closing message is never a lone "✅", even for a closing that carries no reason.
func TestResolvedMessageHasASentence(t *testing.T) {
	s, _ := newService(t)
	snap := snapshot("pve1", 0)
	c := s.compose(ctx, Resolved{Channel: Channel{Language: "pt-BR"}}, &Delivery{payload: payload{Event: incident.EventResolved, Incident: &snap}})
	if got := c.text(incident.EventResolved); got == "✅" || !strings.HasPrefix(got, "✅ O incidente “O host pve1 está fora do ar” foi encerrado") {
		t.Errorf("resolved: %q", got)
	}
}

// MESSAGES.md, last pass: a count is a whole number with its unit, a template never puts ":" right
// after a name or a sentence, a duration inside a sentence is written in words.
func TestPatternHolds(t *testing.T) {
	r := renderer(t, "")
	c := catalog(t)
	for _, lang := range []string{"en", "pt-BR"} {
		for _, k := range c.Codes() {
			id, ok := strings.CutPrefix(k, "notify_reason_threshold_")
			if !ok {
				continue
			}
			got := r.Reason(lang, "@threshold|3.00||>|2|"+id)
			if strings.Contains(got, "3.00") || strings.Contains(got, "3,00") || strings.Contains(got, "{") {
				t.Errorf("%s %s: %q", lang, id, got)
			}
		}
		for _, k := range c.Codes() {
			if !strings.HasPrefix(k, "notify_tpl_") {
				continue
			}
			v := c.Message(lang, k, nil)
			for _, name := range []string{"{target}:", "{title}:", "{subject}:", "{closing}:"} {
				if strings.Contains(v, name) {
					t.Errorf("%s %s: %q puts \":\" after a name", lang, k, v)
				}
			}
		}
	}
	if got := r.Reason("pt-BR", "@threshold|4.00||>|3|linux_container_restart_loop"); got != "reiniciou 4 vezes nos últimos 30 minutos" {
		t.Errorf("restart loop: %q", got)
	}
	if got := r.Reason("pt-BR", "@threshold|1.00||>|7|linux_reboot_required"); got != "há 1 dia" {
		t.Errorf("reboot required: %q", got)
	}
	s := snapshot("web1", 0)
	if got := r.Vars("pt-BR", s, s.OpenedAt.Add(72*time.Minute))["duration"]; got != "1 h 12 min" {
		t.Errorf("duration in words: %q", got)
	}
	if got := Duration(51 * time.Hour); got != "2 d 3 h" {
		t.Errorf("long duration: %q", got)
	}
}

// A channel's template written before spec 099 closes with the closing sentence, not with the
// object's name glued to it ("web1: alex disabled the host web1.").
func TestOldClosingTemplatesRead(t *testing.T) {
	r := renderer(t, "")
	res, by := incident.Disabled, "alex"
	s := snapshot("web1", 0)
	end := s.OpenedAt.Add(12 * time.Minute)
	s.Resolution, s.ResolvedAt, s.EndBy = &res, &end, by
	for _, c := range []struct{ tpl, want string }{
		{"✅ {target}: {summary}", "✅ alex desativou o host web1\nO incidente foi encerrado após 12 min."},
		{"✅ {target} resolvido após {duration}\n{summary}\n{knowledge_link}", "✅ alex desativou o host web1\nO incidente foi encerrado após 12 min."},
	} {
		ch := Channel{Language: "pt-BR", Templates: map[string]string{incident.EventResolved: c.tpl}}
		if got := Render(r.Template(ch, incident.EventResolved), r.Vars("pt-BR", s, end)); got != c.want {
			t.Errorf("%q:\n got  %q\n want %q", c.tpl, got, c.want)
		}
	}
}

// #682: a clock so far behind the stored data that new samples are refused is Epiak's own incident,
// said in both languages: what is behind, by how much, and what comes back.
func TestClockBehindIsSaid(t *testing.T) {
	r := renderer(t, "")
	at := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	s := incident.Snapshot{Root: "epiak:clock", RootName: "Epiak", Severity: inventory.High, Reason: "@clock_behind|10800", OpenedAt: at, ResolvedAt: &at}
	for lang, want := range map[string][3]string{
		"en": {"The clock of the machine Epiak runs on is behind the newest stored data",
			"3 h behind · Epiak stores new measurements again only once the clock reaches the time of the last one stored",
			"The clock of the machine Epiak runs on reached the time of the last stored measurement, and Epiak stores new measurements again"},
		"pt-BR": {"O relógio da máquina onde o Epiak roda está atrasado em relação aos dados já gravados",
			"3 h de atraso · o Epiak só volta a gravar medições novas quando o relógio chegar à hora da última medição gravada",
			"O relógio da máquina onde o Epiak roda chegou à hora da última medição gravada, e o Epiak voltou a gravar medições novas"},
	} {
		what, _ := r.Closing(lang, s)
		if got := [3]string{r.Situation(lang, s), r.Reason(lang, s.Reason), what}; got != want {
			t.Errorf("%s:\n got %q\nwant %q", lang, got, want)
		}
	}
}
