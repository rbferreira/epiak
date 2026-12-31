// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package cause

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/i18n"
)

// Words turns candidates into sentences for one reader.
type Words struct {
	Catalog *i18n.Catalog
	// Reason renders an incident's failure reason as messages say it (notify.Renderer.Reason).
	Reason func(lang, reason string) string
	// Name renders the name of an incident that is a situation and not an object ("@code|host|…") as
	// its title says it (notify.Renderer.Name).
	Name func(lang, name string) string
	// Location is Epiak's time zone for candidate timestamps; nil uses UTC.
	Location func() *time.Location
}

func (w Words) loc() *time.Location {
	if w.Location != nil {
		if l := w.Location(); l != nil {
			return l
		}
	}
	return time.UTC
}

// Text is the candidate's sentence in lang.
func (w Words) Text(lang string, c Candidate) string {
	p := c.Params
	ago := w.msg(lang, "cause_minutes", map[string]any{"n": p["minutes"]})
	switch c.Kind {
	case Dependency, Nearby:
		reason := p["reason"]
		if w.Reason != nil {
			reason = w.Reason(lang, reason)
		}
		if name := p["name"]; w.Name != nil && strings.HasPrefix(name, "@") { // a whole sentence, which opens nothing by itself (#457)
			return w.msg(lang, "cause_"+c.Kind+"_situation", map[string]any{"situation": w.Name(lang, name), "id": p["id"], "ago": ago})
		}
		return w.msg(lang, "cause_"+c.Kind, map[string]any{"name": p["name"], "id": p["id"], "ago": ago, "reason": reason})
	case Change:
		return w.msg(lang, "cause_change", map[string]any{"object": w.object(lang, p["object"]), "verb": w.verb(lang, p["action"]),
			"who": p["who"], "ago": ago})
	case Event:
		if p["event"] == agentproto.EventShutdown {
			at := p["time"]
			if !c.At.IsZero() {
				at = c.At.In(w.loc()).Format("15:04")
			}
			kindKey := "cause_shutdown_" + p["kind"]
			if p["kind"] != "" && w.Catalog.Has(kindKey) {
				return w.msg(lang, "cause_event_shutdown_kind", map[string]any{
					"host": p["host"],
					"time": at,
					"kind": w.msg(lang, kindKey, nil),
				})
			}
			return w.msg(lang, "cause_event_shutdown", map[string]any{
				"host": p["host"],
				"time": at,
			})
		}
		code := "cause_event_" + p["event"]
		switch {
		case p["event"] == "reboot" && p["shutdown"] != "":
			code += "_" + p["shutdown"]
		case p["event"] == "oom_kill" && p["process"] != "":
			code += "_process"
		}
		detail := p["where"]
		if p["event"] == "kernel_fault" {
			if detail != "" && p["func"] != "" {
				detail += ", " + p["func"]
			}
			switch {
			case p["msg"] != "" && detail != "":
				detail = p["msg"] + " (" + detail + ")"
			case p["msg"] != "":
				detail = p["msg"]
			}
			if detail != "" {
				code += "_detail"
			}
		}
		if !w.Catalog.Has(code) {
			code = "cause_event_other"
		}
		return w.msg(lang, code, map[string]any{"host": p["host"], "process": p["process"], "container": p["container"],
			"port": p["proto"] + "/" + p["port"], "detail": detail, "ago": ago})
	case Metric:
		what := w.name(lang, "cause_chart_"+p["chart"], p["chart"])
		if s := p["series"]; s != "" && s != p["chart"] && !strings.HasSuffix(p["chart"], "_"+s) {
			what += " " + w.name(lang, "cause_series_"+s, s)
		}
		if p["where"] != "" {
			what += " " + p["where"]
		}
		return w.msg(lang, "cause_metric", map[string]any{"what": what, "host": p["host"], "value": formatValue(lang, p["value"], p["unit"]),
			"low": formatValue(lang, p["low"], p["unit"]), "high": formatValue(lang, p["high"], p["unit"])})
	}
	return ""
}

func (w Words) msg(lang, code string, params map[string]any) string {
	return w.Catalog.Message(lang, code, params)
}

// name is the catalog's word for code, or fallback when the catalog has none.
func (w Words) name(lang, code, fallback string) string {
	if !w.Catalog.Has(code) {
		return fallback
	}
	return w.Catalog.Message(lang, code, nil)
}

func (w Words) object(lang, object string) string {
	if object == "" {
		return w.msg(lang, "cause_object_server", nil)
	}
	return object
}

// verb says what an audit action did.
func (w Words) verb(lang, action string) string {
	_, v, _ := strings.Cut(action, ".")
	switch v {
	case "create", "update", "delete", "override", "override_removed", "run", "install", "import", "update_all":
	default:
		v = "update"
	}
	return w.msg(lang, "cause_verb_"+v, nil)
}

// formatValue writes a chart value with its unit, briefly, with the decimal comma where lang uses
// it ("63,1 MiB" in Portuguese).
func formatValue(lang, raw, unit string) string {
	out := formatPlain(raw, unit)
	if p, _, _ := strings.Cut(lang, "-"); p == "pt" && out != raw {
		out = strings.Replace(out, ".", ",", 1)
	}
	return out
}

func formatPlain(raw, unit string) string {
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return raw
	}
	switch unit {
	case "ratio":
		return strconv.FormatFloat(math.Round(v*1000)/10, 'f', -1, 64) + "%"
	case "percent":
		return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64) + "%"
	case "bytes":
		return bytes(v)
	case "bytes_per_second":
		return bytes(v) + "/s"
	case "celsius":
		return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64) + " °C"
	}
	return strconv.FormatFloat(v, 'g', 3, 64)
}

func bytes(v float64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	i := 0
	for math.Abs(v) >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	return strconv.FormatFloat(v, 'g', 3, 64) + " " + units[i]
}
