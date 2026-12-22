// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/server"
)

func (a *API) registerNotifications() {
	a.handle("GET", "/channels", access{perm: auth.PermRead}, a.listChannels)
	a.handle("POST", "/channels", access{perm: auth.PermAdmin}, a.createChannel)
	a.handle("GET", "/channels/{id}", access{perm: auth.PermRead}, a.getChannel)
	a.handle("PATCH", "/channels/{id}", access{perm: auth.PermAdmin}, a.updateChannel)
	a.handle("DELETE", "/channels/{id}", access{perm: auth.PermAdmin}, a.deleteChannel)
	a.handle("POST", "/channels/{id}/test", access{perm: auth.PermAdmin}, a.testChannel)
	a.handle("POST", "/channels/{id}/preview", access{perm: auth.PermRead, readOnly: true}, a.previewChannel)
	a.handle("GET", "/templates", access{perm: auth.PermRead}, a.listTemplates)
	a.handle("GET", "/deliveries", access{perm: auth.PermRead}, a.listDeliveries)
}

type channelView struct {
	notify.Channel
	SecretOnce string               `json:"secret_once,omitempty"`
	Status     notify.ChannelStatus `json:"status"`
	// URLHasCredentials is true when the stored URL carries a user or password from before they
	// were refused on write; the URL shown has them removed (spec 034).
	URLHasCredentials bool `json:"url_has_credentials"`
}

func (a *API) channelView(r *http.Request, c notify.Channel, once string) channelView {
	var has bool
	st := a.Notify.Status(r.Context(), c.ID)
	st.LastErrorCode = codeOf(st.LastError)
	st.LastError = a.reasonText(r, st.LastError)
	c.URL, has = secrets.RedactURL(c.URL)
	return channelView{Channel: c, SecretOnce: once, Status: st, URLHasCredentials: has}
}

// channelFor hides a webhook's or ntfy server's query string, and an ntfy topic (the only secret of
// a topic with no access token), from a caller below administrator, who alone edits channels
// (spec 082, E5).
func channelFor(p auth.Principal, v channelView) channelView {
	if !p.Allows(auth.PermAdmin) {
		v.URL = secrets.HideQuery(v.URL)
		v.Topic = ""
	}
	return v
}

func (a *API) listChannels(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	cs, err := a.Channels.List(r.Context())
	if err != nil {
		return err
	}
	out := make([]channelView, len(cs))
	for i, c := range cs {
		out[i] = channelFor(p, a.channelView(r, c, ""))
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) getChannel(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	c, err := a.Channels.Get(r.Context(), id)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(c.Version, 10))
	server.WriteJSON(w, http.StatusOK, channelFor(p, a.channelView(r, c, "")))
	return nil
}

type channelInput struct {
	Name             *string            `json:"name"`
	Kind             *string            `json:"kind"`
	Language         *string            `json:"language"`
	ChatID           *string            `json:"chat_id"`
	URL              *string            `json:"url"`
	Host             *string            `json:"host"`
	Port             *int               `json:"port"`
	Security         *string            `json:"security"`
	Username         *string            `json:"username"`
	From             *string            `json:"from"`
	To               *[]string          `json:"to"`
	Topic            *string            `json:"topic"`
	Secret           *string            `json:"secret"`
	RegenerateSecret bool               `json:"regenerate_secret"`
	Templates        *map[string]string `json:"templates"`
	Enabled          *bool              `json:"enabled"`
	// QuietHours is the block of spec 080, or null to remove it; absent leaves it as it is.
	QuietHours optionalQuiet `json:"quiet_hours"`
}

// optionalQuiet tells a block that was left out from one that is null.
type optionalQuiet struct {
	Set   bool
	Value *notify.Quiet
}

func (o *optionalQuiet) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		return nil
	}
	var q notify.Quiet
	if err := json.Unmarshal(b, &q); err != nil {
		return err
	}
	o.Value = &q
	return nil
}

func (in channelInput) apply(c *notify.Channel) (secret string, fields []string) {
	set := func(name string, present bool, fn func()) {
		if present {
			fn()
			fields = append(fields, name)
		}
	}
	set("name", in.Name != nil, func() { c.Name = *in.Name })
	set("language", in.Language != nil, func() { c.Language = *in.Language })
	set("chat_id", in.ChatID != nil, func() { c.ChatID = *in.ChatID })
	set("url", in.URL != nil, func() { c.URL = *in.URL })
	set("host", in.Host != nil, func() { c.Host = *in.Host })
	set("port", in.Port != nil, func() { c.Port = *in.Port })
	set("security", in.Security != nil, func() { c.Security = *in.Security })
	set("username", in.Username != nil, func() { c.Username = *in.Username })
	set("from", in.From != nil, func() { c.From = *in.From })
	set("to", in.To != nil, func() { c.To = *in.To })
	set("topic", in.Topic != nil, func() { c.Topic = *in.Topic })
	set("secret", in.Secret != nil, func() {
		secret = *in.Secret
		c.ClearSecret = secret == "" // "": remove it, for a kind whose secret is optional
	})
	set("templates", in.Templates != nil, func() { c.Templates = *in.Templates })
	set("enabled", in.Enabled != nil, func() { c.Enabled = *in.Enabled })
	set("quiet_hours", in.QuietHours.Set, func() { c.QuietHours = in.QuietHours.Value })
	if in.RegenerateSecret {
		fields = append(fields, "secret")
	}
	return secret, fields
}

func (a *API) createChannel(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in channelInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name == nil || in.Kind == nil || in.RegenerateSecret {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	c := notify.Channel{Kind: *in.Kind, Language: p.User.Language, Enabled: true}
	secret, _ := in.apply(&c)
	created, once, err := a.Channels.Create(r.Context(), c, secret)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "channel.create", "channel:"+created.Name, nil)
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(created.Version, 10))
	server.WriteJSON(w, http.StatusCreated, a.channelView(r, created, once))
	return nil
}

func (a *API) updateChannel(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in channelInput
	if err := decode(r, &in); err != nil {
		return err
	}
	c, err := a.Channels.Get(r.Context(), id)
	if err != nil {
		return err
	}
	if in.Kind != nil && *in.Kind != c.Kind {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	c.Version = version
	secret, fields := in.apply(&c)
	updated, once, err := a.Channels.Update(r.Context(), c, secret, in.RegenerateSecret)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "channel.update", "channel:"+updated.Name, map[string]any{"fields": fields})
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(updated.Version, 10))
	server.WriteJSON(w, http.StatusOK, a.channelView(r, updated, once))
	return nil
}

func (a *API) deleteChannel(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	c, err := a.Channels.Get(r.Context(), id)
	if err != nil {
		return err
	}
	if err := a.Channels.Delete(r.Context(), id, version); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "channel.delete", "channel:"+c.Name, nil)
	a.changed(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) testChannel(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	c, err := a.Channels.Get(r.Context(), id)
	if err != nil {
		return err
	}
	out := struct {
		OK        bool   `json:"ok"`
		Error     string `json:"error,omitempty" i18n:"coded"`
		ErrorCode string `json:"error_code,omitempty"`
	}{OK: true}
	if err := a.Notify.Test(r.Context(), id); err != nil {
		reason := notify.FailureReason(err)
		out.OK, out.ErrorCode, out.Error = false, codeOf(reason), a.reasonText(r, reason)
	}
	a.record(r.Context(), r, p, "channel.test", "channel:"+c.Name, map[string]any{"ok": out.OK})
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

// sampleIncident fills a preview with believable data.
func (a *API) sampleIncident() incident.Snapshot {
	opened := a.Clock.Now().Add(-72 * time.Minute)
	resolved := a.Clock.Now()
	by := "admin"
	return incident.Snapshot{ID: 42, Root: "host:pve1", RootName: "pve1", Severity: inventory.Critical, State: "open",
		Reason: "@ping_no_reply", OpenedAt: opened, ResolvedAt: &resolved, AcknowledgedBy: &by, ImpactedCount: 3,
		Impacted: []incident.Impact{{Name: "vm-web", Since: opened}, {Name: "vm-db", Since: opened}, {Name: "nginx", Since: opened}}}
}

func (a *API) previewChannel(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Event    string  `json:"event"`
		Template *string `json:"template"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	c, err := a.Channels.Get(r.Context(), id)
	if err != nil {
		return err
	}
	tmpl := a.Renderer.Template(c, in.Event)
	if in.Template != nil {
		tmpl = *in.Template
	}
	if err := notify.ValidateTemplate(in.Event, tmpl); err != nil {
		return err
	}
	vars := a.Renderer.Vars(c.Language, a.sampleIncident(), a.Clock.Now())
	a.Renderer.KnowledgeSample(c.Language, vars)
	a.Renderer.SettleSample(c.Language, in.Event, vars)  // spec 101: the start's wait, the partial, the summary
	a.Renderer.RestartSample(c.Language, in.Event, vars) // spec 116: a host restart message
	text := notify.Render(tmpl, vars)
	server.WriteJSON(w, http.StatusOK, map[string]string{"text": text})
	return nil
}

func (a *API) listTemplates(w http.ResponseWriter, _ *http.Request, _ auth.Principal) error {
	type event struct {
		Event    string            `json:"event"`
		Defaults map[string]string `json:"defaults"`
	}
	out := struct {
		Variables []string `json:"variables"`
		Events    []event  `json:"events"`
	}{Variables: notify.Variables}
	for _, e := range notify.Events {
		ev := event{Event: e, Defaults: map[string]string{}}
		for _, lang := range a.Renderer.Catalog.Languages() {
			ev.Defaults[lang] = a.Renderer.Catalog.Message(lang, "notify_tpl_"+e, nil)
		}
		out.Events = append(out.Events, ev)
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) listDeliveries(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	q := r.URL.Query()
	state := q.Get("state")
	switch state {
	case "all":
		state = ""
	case "", "pending", "sent", "failed", "held", "digested":
	default:
		return server.Errorf(http.StatusBadRequest, "invalid_choice", map[string]any{"field": "state", "allowed": "pending, sent, failed, held, digested, all"})
	}
	limit := 100
	if l := q.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 || n > 1000 {
			return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
		}
		limit = n
	}
	out, err := a.Notify.Deliveries(r.Context(), state, limit)
	if err != nil {
		return err
	}
	a.translateDeliveries(r, out)
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

// translateDeliveries words the last error of each delivery in the reader's language.
func (a *API) translateDeliveries(r *http.Request, ds []notify.Delivery) {
	for i := range ds {
		ds[i].LastErrorCode = codeOf(ds[i].LastError)
		ds[i].LastError = a.reasonText(r, ds[i].LastError)
	}
}
