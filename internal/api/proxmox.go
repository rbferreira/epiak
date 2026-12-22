// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/server"
)

// ProxmoxReaders are the running cluster readers (spec 005): their state.
type ProxmoxReaders interface {
	Status(name string) proxmox.Status
}

func (a *API) registerProxmox() {
	a.handle("GET", "/proxmox/clusters", access{perm: auth.PermRead}, a.listClusters)
	a.handle("POST", "/proxmox/clusters", access{perm: auth.PermAdmin}, a.createCluster)
	a.handle("POST", "/proxmox/test", access{perm: auth.PermAdmin}, a.testNewCluster)
	a.handle("GET", "/proxmox/clusters/{name}", access{perm: auth.PermRead}, a.getCluster)
	a.handle("PATCH", "/proxmox/clusters/{name}", access{perm: auth.PermAdmin}, a.updateCluster)
	a.handle("DELETE", "/proxmox/clusters/{name}", access{perm: auth.PermAdmin}, a.deleteCluster)
	a.handle("POST", "/proxmox/clusters/{name}/test", access{perm: auth.PermAdmin}, a.testCluster)
}

// clusterView is the contract's Cluster: the stored cluster, never its secret, and its reader.
type clusterView struct {
	proxmox.ClusterConfig
	Status proxmox.Status `json:"status"`
	// URLHasCredentials: see channelView (spec 034).
	URLHasCredentials bool `json:"url_has_credentials"`
}

func (a *API) clusterView(r *http.Request, c proxmox.ClusterConfig) clusterView {
	var has bool
	st := a.ProxmoxReaders.Status(c.Name)
	st.LastErrorCode = codeOf(st.LastError)
	st.LastError = a.reasonText(r, st.LastError)
	c.URL, has = secrets.RedactURL(c.URL)
	return clusterView{ClusterConfig: c, Status: st, URLHasCredentials: has}
}

func (a *API) listClusters(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	cs, err := a.Proxmox.List(r.Context())
	if err != nil {
		return err
	}
	out := make([]clusterView, len(cs))
	for i, c := range cs {
		out[i] = a.clusterView(r, c)
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) getCluster(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	c, err := a.Proxmox.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	w.Header().Set("ETag", strconv.FormatInt(c.Version, 10))
	server.WriteJSON(w, http.StatusOK, a.clusterView(r, c))
	return nil
}

// clusterInput is the contract's ClusterInput. Absent fields keep their value on PATCH; an empty
// secret keeps the stored one.
type clusterInput struct {
	Name           *string `json:"name"`
	URL            *string `json:"url"`
	TokenID        *string `json:"token_id"`
	Secret         *string `json:"secret"`
	TLSFingerprint *string `json:"tls_fingerprint"`
	TLSCAPEM       *string `json:"tls_ca_pem"`
	IntervalS      *int64  `json:"interval_s"`
	Enabled        *bool   `json:"enabled"`
}

// apply merges in onto c and returns the new secret, and the changed fields for the audit log.
func (in clusterInput) apply(c *proxmox.ClusterConfig) (secret string, fields []string) {
	set := func(name string, present bool, fn func()) {
		if present {
			fn()
			fields = append(fields, name)
		}
	}
	// The client trusts the authority before the pin, so of the two the one changed now is the newer
	// choice and replaces the other: "confirm this fingerprint" would otherwise change nothing (#540).
	newPin := in.TLSFingerprint != nil && *in.TLSFingerprint != "" && *in.TLSFingerprint != c.TLSFingerprint
	newCA := in.TLSCAPEM != nil && *in.TLSCAPEM != "" && *in.TLSCAPEM != c.TLSCAPEM
	set("url", in.URL != nil, func() { c.URL = *in.URL })
	set("token_id", in.TokenID != nil, func() { c.TokenID = *in.TokenID })
	set("secret", in.Secret != nil && *in.Secret != "", func() { secret = *in.Secret })
	set("tls_fingerprint", in.TLSFingerprint != nil, func() { c.TLSFingerprint = *in.TLSFingerprint })
	set("tls_ca_pem", in.TLSCAPEM != nil, func() { c.TLSCAPEM = *in.TLSCAPEM })
	if newPin && !newCA && c.TLSCAPEM != "" {
		set("tls_ca_pem", true, func() { c.TLSCAPEM = "" })
	}
	if newCA && !newPin && c.TLSFingerprint != "" {
		set("tls_fingerprint", true, func() { c.TLSFingerprint = "" })
	}
	set("interval_s", in.IntervalS != nil, func() { c.IntervalS = *in.IntervalS })
	set("enabled", in.Enabled != nil, func() { c.Enabled = *in.Enabled })
	return secret, fields
}

// clusterTest is what a test read found (the contract's /test answer).
type clusterTest struct {
	Version    string   `json:"version"`
	Nodes      int      `json:"nodes"`
	Guests     int      `json:"guests"`
	Storages   int      `json:"storages"`
	WouldAdd   []string `json:"would_add"`
	WouldAdopt []string `json:"would_adopt"`
}

// contact makes the first contact with a cluster: it answers, the certificate is the one the
// administrator confirmed, the token is accepted and can only read (FR-008).
func contact(ctx context.Context, conn proxmox.Conn) (*proxmox.Client, error) {
	client, err := proxmox.NewClient(conn)
	if err != nil {
		return nil, fieldError("url", "invalid_cluster_url", nil)
	}
	if _, err := client.Check(ctx); err != nil {
		return nil, contactError(err)
	}
	return client, nil
}

// contactError turns a failed first contact into the contract's 422 codes.
func contactError(err error) error {
	var tlsErr *proxmox.TLSUnknownError
	switch {
	case errors.As(err, &tlsErr):
		return server.Errorf(http.StatusUnprocessableEntity, "tls_unknown", map[string]any{"fingerprint": tlsErr.Fingerprint})
	case errors.Is(err, proxmox.ErrTokenRefused):
		return server.Errorf(http.StatusUnprocessableEntity, "token_refused", nil)
	case errors.Is(err, proxmox.ErrNotReadOnly):
		return server.Errorf(http.StatusUnprocessableEntity, "token_not_read_only", nil)
	}
	return server.Errorf(http.StatusUnprocessableEntity, "cluster_unreachable", map[string]any{"error": err.Error()})
}

// test reads the cluster once and says what its first read would add and adopt, changing nothing.
func (a *API) test(ctx context.Context, name string, conn proxmox.Conn) (clusterTest, error) {
	client, err := contact(ctx, conn)
	if err != nil {
		return clusterTest{}, err
	}
	s, err := client.Read(ctx, a.Clock.Now())
	if err != nil {
		return clusterTest{}, contactError(err)
	}
	ch, err := a.Inventory.PreviewProxmox(ctx, name, inventory.ProxmoxMembers(s))
	if err != nil {
		return clusterTest{}, err
	}
	return clusterTest{Version: s.Version.Version, Nodes: len(s.Nodes), Guests: len(s.Guests), Storages: len(s.Storages),
		WouldAdd: nonNil(ch.Added), WouldAdopt: nonNil(ch.Adopted)}, nil
}

// testNewCluster tests a cluster that is not saved yet: the form's "Test" before "Add".
func (a *API) testNewCluster(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	var in clusterInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name == nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	c := proxmox.ClusterConfig{Name: *in.Name, Enabled: true}
	secret, _ := in.apply(&c)
	if err := proxmox.Validate(&c, secret, false); err != nil {
		return err
	}
	res, err := a.test(r.Context(), c.Name, proxmox.Resolved{ClusterConfig: c, Secret: secret}.Conn())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, res)
	return nil
}

func (a *API) testCluster(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	c, err := a.Proxmox.Resolve(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	res, err := a.test(r.Context(), c.Name, c.Conn())
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, res)
	return nil
}

func (a *API) createCluster(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in clusterInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name == nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	c := proxmox.ClusterConfig{Name: *in.Name, Enabled: true}
	secret, _ := in.apply(&c)
	if err := proxmox.Validate(&c, secret, false); err != nil {
		return err
	}
	if _, err := contact(r.Context(), proxmox.Resolved{ClusterConfig: c, Secret: secret}.Conn()); err != nil {
		return err
	}
	created, err := a.Proxmox.Create(r.Context(), c, secret)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "proxmox.create", "proxmox:"+created.Name,
		map[string]any{"url": created.URL, "token_id": created.TokenID, "tls_fingerprint": created.TLSFingerprint})
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(created.Version, 10))
	server.WriteJSON(w, http.StatusCreated, a.clusterView(r, created))
	return nil
}

func (a *API) updateCluster(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	var in clusterInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name != nil && *in.Name != name {
		return server.Errorf(http.StatusBadRequest, "cluster_rename", nil)
	}
	cur, err := a.Proxmox.Resolve(r.Context(), name)
	if err != nil {
		return err
	}
	c := cur.ClusterConfig
	c.Version = version
	secret, fields := in.apply(&c)
	if err := proxmox.Validate(&c, secret, true); err != nil {
		return err
	}
	// A new address, token or certificate is contacted again before it is saved.
	if c.URL != cur.URL || c.TokenID != cur.TokenID || secret != "" || c.TLSFingerprint != cur.TLSFingerprint || c.TLSCAPEM != cur.TLSCAPEM {
		conn := proxmox.Resolved{ClusterConfig: c, Secret: cur.Secret}
		if secret != "" {
			conn.Secret = secret
		}
		if _, err := contact(r.Context(), conn.Conn()); err != nil {
			return err
		}
	}
	updated, err := a.Proxmox.Update(r.Context(), c, secret)
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "proxmox.update", "proxmox:"+name, map[string]any{"fields": fields})
	a.changed(r.Context())
	w.Header().Set("ETag", strconv.FormatInt(updated.Version, 10))
	server.WriteJSON(w, http.StatusOK, a.clusterView(r, updated))
	return nil
}

// deleteCluster stops reading a cluster: the hosts it created go, their history kept; the hosts
// it adopted stay, unlinked.
func (a *API) deleteCluster(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	version, err := ifMatch(r)
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	c, err := a.Proxmox.Get(r.Context(), name)
	if err != nil {
		return err
	}
	if c.Version != version {
		return proxmox.ErrVersionConflict
	}
	// One change: a cluster that cannot be removed keeps the hosts it created (#388).
	var ch inventory.ProxmoxChanges
	err = a.DB.Write(r.Context(), func(tx *sql.Tx) error {
		var err error
		if ch, err = a.Inventory.SyncProxmoxTx(r.Context(), tx, name, nil); err != nil {
			return err
		}
		return a.Proxmox.DeleteTx(r.Context(), tx, name, version)
	})
	if err != nil {
		return err
	}
	a.record(r.Context(), r, p, "proxmox.delete", "proxmox:"+name,
		map[string]any{"hosts_removed": nonNil(ch.Removed), "hosts_unlinked": nonNil(ch.Unlinked)})
	a.changed(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}
