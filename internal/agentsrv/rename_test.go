// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/hostrename"
)

// Spec 036: an agent keeps working, with the certificate it has, when its host is renamed.
func TestAgentKeepsWorkingAfterARename(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	if a.cert.Host != "web1" {
		t.Fatalf("enrolled as %q", a.cert.Host)
	}
	_, _, closeStream := openStream(t, e, a, "0.3.0")
	defer closeStream()
	waitFor(t, "connected under the old name", func() bool { return e.svc.Connected("web1") })
	if code, _ := a.post(t, e.srv.URL, agentproto.PathHeartbeat, []byte(`{"version":"0.3.0"}`)); code != 204 {
		t.Fatalf("heartbeat before: %d", code)
	}

	h, err := e.inv.GetHost(ctx, "web1")
	if err != nil {
		t.Fatal(err)
	}
	rn := &hostrename.Store{DB: e.db, Inventory: e.inv}
	if _, err := rn.Rename(ctx, "web1", "web2", h.Version); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.HostRenamed(ctx, "web1", "web2"); err != nil {
		t.Fatal(err)
	}

	// What the service knew of the agent moved with it: a rename is not a silence.
	e.svc.mu.Lock()
	moved := e.svc.contact["web2"] != nil && e.svc.contact["web1"] == nil
	e.svc.mu.Unlock()
	if !moved {
		t.Error("the contact record did not follow the rename")
	}
	// The stream of the old name was ended, so the agent connects again, under the new one.
	waitFor(t, "the old stream ended", func() bool { return !e.svc.Connected("web1") })

	// The same certificate (common name web1) is the host's: its samples are written under web2.
	if code, body := a.post(t, e.srv.URL, agentproto.PathWrite, []byte("batch")); code != 204 {
		t.Fatalf("write after the rename: %d %s", code, body)
	}
	e.writer.mu.Lock()
	id := strings.Join(e.writer.identity[len(e.writer.identity)-1], ",")
	e.writer.mu.Unlock()
	if id != "job,node,instance,web2,host,web2" {
		t.Errorf("identity after the rename: %q", id)
	}
	_, _, closeAgain := openStream(t, e, a, "0.3.0")
	defer closeAgain()
	waitFor(t, "connected under the new name", func() bool { return e.svc.Connected("web2") })

	// A renewal issues the new name, and that certificate works too.
	_, csr := newCSR(t)
	body, _ := json.Marshal(agentproto.RenewRequest{CSR: csr})
	code, raw := a.post(t, e.srv.URL, agentproto.PathRenew, body)
	if code != 200 {
		t.Fatalf("renew: %d %s", code, raw)
	}
	var renewed agentproto.Certificate
	if err := json.Unmarshal([]byte(raw), &renewed); err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode([]byte(renewed.Certificate))
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil || leaf.Subject.CommonName != "web2" || renewed.Host != "web2" {
		t.Errorf("renewed certificate: %v host %q err %v", leaf.Subject, renewed.Host, err)
	}
}
