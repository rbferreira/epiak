// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rbferreira/epiak/pluginkit"
)

const payload = `{"items":[
 {"id":"srv1","type":"server","name":"pve1","status":"running","address":"192.0.2.10","mac":"00:00:5E:00:53:01"},
 {"id":"vm1","type":"vm","name":"web","status":"stopped","host":"srv1"},
 {"id":"app1","type":"app","name":"shop","status":"failed","host":"srv1"},
 {"id":"app2","type":"app","name":"blog","status":"degraded","host":"srv1"}]}`

// The plugin's own functions run natively: the kit's HTTP client then talks to the test server.
func TestDiscover(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/objects" || r.Header.Get("Authorization") != "Bearer secret" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()
	s := pluginkit.Settings{"url": srv.URL + "/", "token": "secret"}

	objs, err := discover(s)
	if err != nil || len(objs) != 4 {
		t.Fatalf("%+v %v", objs, err)
	}
	want := []struct{ id, kind, state, parent string }{
		{"srv1", pluginkit.KindNode, pluginkit.StateUp, ""},
		{"vm1", pluginkit.KindGuest, pluginkit.StateStopped, "srv1"},
		{"app1", pluginkit.KindApplication, pluginkit.StateDown, "srv1"},
		{"app2", pluginkit.KindApplication, pluginkit.StateUnknown, "srv1"},
	}
	for i, w := range want {
		if o := objs[i]; o.ID != w.id || o.Kind != w.kind || o.State != w.state || o.Parent != w.parent {
			t.Errorf("object %d: %+v", i, o)
		}
	}
	if objs[0].Identifiers["mac"] != "00:00:5e:00:53:01" || objs[0].Addresses[0] != "192.0.2.10" {
		t.Errorf("identifiers: %+v", objs[0])
	}
	if err := test(s); err != nil {
		t.Errorf("test: %v", err)
	}
}

func TestErrorsAreCoded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", http.StatusUnauthorized) }))
	defer srv.Close()
	_, err := discover(pluginkit.Settings{"url": srv.URL})
	if e, ok := err.(*pluginkit.Error); !ok || e.Code != "unauthorized" {
		t.Fatalf("%v", err)
	}
	if _, err := discover(pluginkit.Settings{}); err == nil {
		t.Fatal("no address, no error")
	}
}

func TestDescribeIsTheContract(t *testing.T) {
	d := describe()
	if d.Name == "" || len(d.Hosts) != 1 || d.Hosts[0] != "url" {
		t.Fatalf("%+v", d)
	}
}
