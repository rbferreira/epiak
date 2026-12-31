// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/incident"
)

// The sentences of docs/design/MESSAGES.md (spec 099): a title says the situation with its subject
// named by kind ("O host web1 está fora do ar"), a closing says what ended or what was done and
// then that the incident closed, a recovery says what came back.

// kind is what an incident's object is, for its subject and its sentences, and the host it belongs
// to when there is one.
func (r *Renderer) kind(s incident.Snapshot) (k, host string) {
	root := s.Root
	switch {
	case strings.HasSuffix(root, "/blips"):
		return "blips", r.hostOfCheck(s)
	case strings.HasSuffix(root, "/notice"):
		return "notice", r.hostOfCheck(s)
	case strings.HasPrefix(root, "host:"):
		return "host", strings.TrimPrefix(root, "host:")
	case strings.HasPrefix(root, "agent:"):
		return "agent", strings.TrimPrefix(root, "agent:")
	case strings.HasPrefix(root, "check:"):
		return "check", r.hostOfCheck(s)
	case strings.HasPrefix(root, "container:"):
		h, _, _ := strings.Cut(strings.TrimPrefix(root, "container:"), "/")
		return "container", h
	case strings.HasPrefix(root, "docker:"):
		return "docker", strings.TrimPrefix(root, "docker:")
	case strings.HasPrefix(root, "target:"):
		return "target", ""
	case strings.HasPrefix(root, "proxmox:"), strings.HasPrefix(root, "coolify:"), strings.HasPrefix(root, "plugin:"):
		k, _, _ := strings.Cut(root, ":")
		return k, ""
	case root == "epiak:backup", root == "epiak:rollups", root == "epiak:clock":
		return strings.TrimPrefix(root, "epiak:"), ""
	case strings.HasPrefix(root, "epiak:channel/"):
		return "channel", ""
	case strings.HasPrefix(root, "threshold:") && strings.HasPrefix(s.RootName, "@"):
		return "package", codedPart(s.RootName, 0)
	case strings.HasPrefix(root, "threshold:"):
		return "rule", ""
	}
	return "other", ""
}

// hostOfCheck is the host of a host's micro-outages, or of a check: the engine's word when it knows
// the object, its name ("git1/http") only when it does not; "" for a check of its own.
func (r *Renderer) hostOfCheck(s incident.Snapshot) string {
	if h, ok := strings.CutPrefix(s.Root, "host:"); ok {
		return strings.TrimSuffix(h, "/blips")
	}
	if r.HostOf != nil {
		key := strings.TrimSuffix(strings.TrimSuffix(s.Root, "/blips"), "/notice")
		if h, known := r.HostOf(key); known {
			return h
		}
	}
	return hostOfName(s)
}

// hostOfName is the host of a host's micro-outages, or of a check by its name ("git1/http"); ""
// for a check of its own.
func hostOfName(s incident.Snapshot) string {
	if h, ok := strings.CutPrefix(s.Root, "host:"); ok {
		return strings.TrimSuffix(h, "/blips")
	}
	h, _, ok := strings.Cut(s.RootName, "/")
	if !ok {
		return ""
	}
	return h
}

// codedPart is the i-th parameter of a coded name ("@code|web1|/var": 0 is web1).
func codedPart(name string, i int) string {
	_, rest, _ := strings.Cut(strings.TrimPrefix(name, "@"), "|")
	parts := strings.Split(rest, "|")
	if i < len(parts) {
		return parts[i]
	}
	return ""
}

// subject names an incident's object by kind, with its article, in lowercase: "o host web1",
// "a checagem http de git1", "the agent of web1".
func (r *Renderer) subject(lang string, s incident.Snapshot) string {
	k, host := r.kind(s)
	msg := func(code string, p map[string]any) string { return r.Catalog.Message(lang, "notify_subject_"+code, p) }
	switch k {
	case "host", "agent", "docker":
		return msg(k, map[string]any{"host": host})
	case "check", "notice", "blips":
		name := s.RootName
		if k == "blips" && strings.HasPrefix(s.Root, "host:") {
			return msg("host", map[string]any{"host": host})
		}
		if host != "" {
			c := strings.TrimPrefix(name, host+"/")
			if k == "notice" {
				return msg("notice", map[string]any{"check": c, "host": host})
			}
			return msg("check", map[string]any{"check": c, "host": host})
		}
		if k == "notice" {
			return msg("notice_plain", map[string]any{"check": name})
		}
		return msg("check_plain", map[string]any{"check": name})
	case "container":
		return msg("container", map[string]any{"name": r.Name(lang, s.RootName)})
	case "package":
		code := strings.TrimPrefix(strings.SplitN(s.RootName, "|", 2)[0], "@")
		if strings.HasPrefix(code, "linux_container_") {
			return msg("container", map[string]any{"name": r.Name(lang, "@container|"+host+"|"+codedPart(s.RootName, 1))})
		}
		return msg("host", map[string]any{"host": host})
	case "rule":
		return msg("rule", map[string]any{"name": s.RootName})
	case "target", "proxmox", "coolify", "plugin", "channel":
		name := s.RootName
		if k == "channel" {
			name = strings.TrimPrefix(s.Root, "epiak:channel/")
		}
		return msg(k, map[string]any{"name": name})
	case "backup", "rollups", "clock":
		return msg(k, nil)
	}
	return s.RootName
}

// Subject is who an incident is about, by kind, as the start of a sentence: "O host web1".
func (r *Renderer) Subject(lang string, s incident.Snapshot) string {
	return sentence(r.subject(lang, s))
}

// sentence makes a lowercase clause the start of a sentence.
func sentence(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// situation is the title of an incident whose object Epiak names itself only by its name: the
// sentence of its kind ("O host web1 está fora do ar"). A package's title is its own sentence.
func (r *Renderer) situation(lang string, s incident.Snapshot) string {
	k, _ := r.kind(s)
	switch k {
	case "package":
		return r.Name(lang, s.RootName)
	case "other":
		return r.Name(lang, s.RootName)
	}
	return sentence(r.Catalog.Message(lang, "notify_title_"+k, map[string]any{"subject": r.subject(lang, s)}))
}

// Situation is the title of an incident as a sentence, whatever its object (MESSAGES.md, rule 1):
// an out-of-memory incident says what the kernel log showed, a package's limit its own sentence,
// anything else the sentence of its kind.
func (r *Renderer) Situation(lang string, s incident.Snapshot) string {
	if f := r.oomLook(s); f.ok {
		return r.titleOf(lang, s, f)
	}
	return r.situation(lang, s)
}

// portLabel is a UniFi port's name in words: "Port 7" is "porta 7"; a name of its own stays.
func (r *Renderer) portLabel(lang, name string) string {
	if n, ok := strings.CutPrefix(name, "Port "); ok {
		if _, err := strconv.Atoi(n); err == nil {
			return r.Catalog.Message(lang, "notify_unifi_port", map[string]any{"n": n})
		}
	}
	return r.Catalog.Message(lang, "notify_unifi_port_named", map[string]any{"name": name})
}

// Part is how a host's row calls an incident of one of its limits: the title without the host
// ("pouca memória"), for a package's limit; "" for any other incident.
func (r *Renderer) Part(lang string, s incident.Snapshot) string {
	if k, _ := r.kind(s); k != "package" {
		return ""
	}
	code := strings.TrimPrefix(strings.SplitN(s.RootName, "|", 2)[0], "@")
	if !r.Catalog.Has("notify_part_" + code) {
		return ""
	}
	return r.Catalog.Message(lang, "notify_part_"+code, r.codeParams(lang, code, s.RootName))
}

// codeParams are the parts of a package limit's coded name as its words use them: a container by
// its title, a UniFi port by its label, a systemd unit without ".service".
func (r *Renderer) codeParams(lang, code, name string) map[string]any {
	p := map[string]any{"1": codedPart(name, 0), "2": codedPart(name, 1), "3": codedPart(name, 2)}
	if strings.HasPrefix(code, "linux_container_") {
		t := ""
		if r.ContainerTitle != nil {
			t = r.ContainerTitle(codedPart(name, 0), codedPart(name, 1))
		}
		switch {
		case t != "":
			p["2"] = t
		case looksLikeID(codedPart(name, 1)): // a resource that is gone: its id says nothing
			p["2"] = r.Catalog.Message(lang, "notify_container_unnamed", nil)
		}
	}
	if strings.HasPrefix(code, "unifi_port_") {
		p["2"] = r.portLabel(lang, codedPart(name, 1))
	}
	if code == "linux_unit_failed" || code == "linux_task_failed" {
		p["2"] = strings.TrimSuffix(codedPart(name, 1), ".service")
	}
	return p
}

// object names what a package's limit watches by its kind and its name, as a person says it
// (MESSAGES.md, rule 8): "o serviço nginx no host web1". Anything else is named by its subject.
func (r *Renderer) object(lang string, s incident.Snapshot) string {
	if k, _ := r.kind(s); k != "package" {
		return r.subject(lang, s)
	}
	code := strings.TrimPrefix(strings.SplitN(s.RootName, "|", 2)[0], "@")
	if r.Catalog.Has("notify_object_" + code) {
		return r.Catalog.Message(lang, "notify_object_"+code, r.codeParams(lang, code, s.RootName))
	}
	title := s.RootName // a limit this version has no words for keeps its own name
	if r.Catalog.Has("notify_name_" + code) {
		title = r.Name(lang, s.RootName)
	}
	return r.Catalog.Message(lang, "notify_object_limit", map[string]any{"title": title})
}

// of puts "de" before a noun phrase that starts with its article, contracted as Portuguese does
// ("o serviço" → "do serviço"); English sentences say "of" or "for" themselves.
func of(lang, phrase string) string {
	if !strings.HasPrefix(lang, "pt") {
		return phrase
	}
	for _, a := range [][2]string{{"os ", "dos "}, {"as ", "das "}, {"o ", "do "}, {"a ", "da "}} {
		if rest, ok := strings.CutPrefix(phrase, a[0]); ok {
			return a[1] + rest
		}
	}
	return "de " + phrase
}

// Watched is how a watch of a fix (spec 090) names what it watches, in lang (MESSAGES.md): the
// noun phrase of what a limit measures ("a memória livre do host web1"), and, for a limit that
// counts events or flags a state, the clause of its good side, with n the most events the watch
// lets through ("o contêiner image-resizer no host docker1 parar de reiniciar"). A check, a host
// or anything else is named by its kind ("a checagem http de git1"). measure is never "".
func (r *Renderer) Watched(lang, key, name string, n int) (measure, event string) {
	s := incident.Snapshot{Root: key, RootName: name}
	k, _ := r.kind(s)
	if k != "package" {
		return r.subject(lang, s), ""
	}
	code := strings.TrimPrefix(strings.SplitN(name, "|", 2)[0], "@")
	p := r.codeParams(lang, code, name)
	title := name // a limit this version has no words for keeps its own name
	if r.Catalog.Has("notify_name_" + code) {
		title = r.Name(lang, name)
	}
	measure = r.Catalog.Message(lang, "notify_watch_measure_limit", map[string]any{"title": title})
	if r.Catalog.Has("notify_watch_measure_" + code) {
		measure = r.Catalog.Message(lang, "notify_watch_measure_"+code, p)
	}
	if !r.Catalog.Has("notify_watch_measure_"+code) && r.Catalog.Has("notify_watch_stop_"+code) {
		measure = r.subject(lang, s) // an event is about its object: "o contêiner blog no host docker1"
	}
	switch {
	case n > 0 && r.Catalog.Has("notify_watch_atmost_"+code):
		p["times"] = r.times(lang, n)
		event = r.Catalog.Message(lang, "notify_watch_atmost_"+code, p)
	case r.Catalog.Has("notify_watch_stop_" + code):
		event = r.Catalog.Message(lang, "notify_watch_stop_"+code, p)
	}
	return measure, event
}

// Closing is how an incident ended, in two parts (MESSAGES.md, rule 4): what ended or what was
// done, with who when Epiak knows it, and the sentence that the incident closed. Something only
// noted ends with one sentence and no second part. Both are "" while it is open.
func (r *Renderer) Closing(lang string, s incident.Snapshot) (what, closed string) {
	if s.Resolution == nil {
		if s.ResolvedAt == nil {
			return "", "" // still open: nothing ended
		}
		rec := incident.Recovered // a closing without its reason, from before reasons were stored, came back
		s.Resolution = &rec
	}
	msg := func(code string, p map[string]any) string { return r.Catalog.Message(lang, code, p) }
	_, host := r.kind(s)
	subject := r.subject(lang, s)
	object := r.object(lang, s) // a limit is named by what it watches, never "this limit" (#429)
	named := map[string]any{"host": host, "object": object, "of_object": of(lang, object)}
	closed = msg("notify_closed", nil)
	switch *s.Resolution {
	case incident.Noted:
		return msg("notify_closing_noted", nil), ""
	case incident.Merged:
		into := ""
		if s.MergedInto != nil {
			into = strconv.FormatInt(*s.MergedInto, 10)
		}
		return msg("notify_closing_merged", map[string]any{"into": into}), ""
	case incident.OnDemand, incident.Disabled:
		code := "notify_closing_" + *s.Resolution
		if s.EndBy != "" {
			code += "_by"
		}
		return msg(code, map[string]any{"host": host, "by": s.EndBy}), closed
	case incident.InMaintenance:
		return sentence(msg("notify_closing_maintenance", map[string]any{"subject": subject})), msg("notify_closed_maintenance", nil)
	case incident.Removed:
		if s.EndRemovedHost != "" { // its host was removed, so everything of it closed
			if s.EndBy != "" {
				return msg("notify_closing_host_removed_by", map[string]any{"by": s.EndBy, "host": s.EndRemovedHost}), closed
			}
			return msg("notify_closing_host_removed", map[string]any{"host": s.EndRemovedHost}), closed
		}
		if s.EndBy != "" {
			return msg("notify_closing_removed_by", map[string]any{"by": s.EndBy, "subject": subject}), closed
		}
		k, _ := r.kind(s)
		if k == "container" || (k == "package" && strings.HasPrefix(s.RootName, "@linux_container_")) {
			return sentence(msg("notify_closing_gone", map[string]any{"subject": subject})), closed
		}
		if k == "package" || k == "rule" {
			return msg("notify_closing_limit_off", named), closed
		}
		return msg("notify_closing_removed", map[string]any{"subject": subject}), closed
	case incident.Accepted:
		if s.EndBy != "" {
			return msg("notify_closing_accepted_by", map[string]any{"by": s.EndBy}), closed
		}
		return msg("notify_closing_accepted", nil), closed
	case incident.NoData:
		if host != "" {
			return msg("notify_closing_no_data", named), closed
		}
		return msg("notify_closing_no_data_plain", named), closed
	}
	// Recovered: what came back, with its value when the closing result carried one.
	if s.EndRecoveryS > 0 {
		closed = msg("notify_closed_stable", map[string]any{"duration": Duration(time.Duration(s.EndRecoveryS) * time.Second)})
	}
	return r.back(lang, s, subject, host), closed
}

// back says what came back: a package's limit by its own sentence and the value that closed it,
// any other object by its kind.
func (r *Renderer) back(lang string, s incident.Snapshot, subject, host string) string {
	k, _ := r.kind(s)
	if k != "package" {
		code := "notify_back_" + k
		if !r.Catalog.Has(code) {
			code = "notify_back_other"
		}
		return sentence(r.Catalog.Message(lang, code, map[string]any{"subject": subject}))
	}
	code := strings.TrimPrefix(strings.SplitN(s.RootName, "|", 2)[0], "@")
	object := r.object(lang, s)
	p := map[string]any{"host": host, "label": codedPart(s.RootName, 1), "subject": subject, "object": object, "of_object": of(lang, object)}
	if code == "linux_unit_failed" || code == "linux_task_failed" {
		p["label"] = strings.TrimSuffix(codedPart(s.RootName, 1), ".service")
	}
	if strings.HasPrefix(code, "unifi_port_") {
		p["label"] = r.portLabel(lang, codedPart(s.RootName, 1))
	}
	if !r.Catalog.Has("notify_back_" + code) {
		return r.Catalog.Message(lang, "notify_back_limit", p)
	}
	// "@threshold|12.5|percent|<|5|linux_memory_available": the value and the limit.
	if parts := strings.Split(strings.TrimPrefix(s.EndBack, "@threshold|"), "|"); strings.HasPrefix(s.EndBack, "@threshold|") && len(parts) >= 4 {
		unit := parts[1]
		switch unit {
		case "percent":
			unit = "%"
		case "":
		default:
			unit = " " + unit
		}
		p["value"] = localNumber(lang, trimZeros(parts[0])) + unit
		p["limit"] = localNumber(lang, trimZeros(parts[3])) + unit
		if r.Catalog.Has("notify_back_" + code + "_value") {
			return sentence(r.Catalog.Message(lang, "notify_back_"+code+"_value", p))
		}
	}
	return sentence(r.Catalog.Message(lang, "notify_back_"+code, p))
}

// looksLikeID says a container's name is an id a tool gave it (Coolify's uuid, Docker's hash), not
// a name a person chose: long, and only lowercase letters and digits.
func looksLikeID(name string) bool {
	if len(name) < 12 {
		return false
	}
	letters, digits := 0, 0
	for _, c := range name {
		switch {
		case c >= 'a' && c <= 'z':
			letters++
		case c >= '0' && c <= '9':
			digits++
		default:
			return false
		}
	}
	return letters > 0 && digits > 0
}
