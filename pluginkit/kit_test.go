// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package pluginkit

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func register(p Plugin) { registered = p }

func TestDescribeJSONFillsTheABI(t *testing.T) {
	register(Plugin{Describe: func() Description { return Description{Name: "x", Version: "1", Title: "X"} }})
	var d map[string]any
	if err := json.Unmarshal(DescribeJSON(), &d); err != nil {
		t.Fatal(err)
	}
	if d["abi"] != ABI || d["name"] != "x" {
		t.Fatalf("%v", d)
	}
	if _, ok := d["settings"].([]any); !ok {
		t.Fatalf("settings must be an array, not null: %v", d["settings"])
	}
	if _, ok := d["hosts"].([]any); !ok {
		t.Fatalf("hosts must be an array, not null: %v", d["hosts"])
	}
}

func TestDiscoverJSON(t *testing.T) {
	register(Plugin{Discover: func(s Settings) ([]Object, error) {
		if s.String("fail") != "" {
			return nil, Errorf("boom", "it broke")
		}
		if s.Bool("panic") {
			panic("oops")
		}
		return []Object{{ID: "a", Kind: KindNode, Name: s.String("name")}}, nil
	}})
	var ok struct {
		Objects []Object `json:"objects"`
	}
	if err := json.Unmarshal(DiscoverJSON([]byte(`{"name":"n"}`)), &ok); err != nil || len(ok.Objects) != 1 || ok.Objects[0].State != StateUnknown {
		t.Fatalf("%+v %v", ok, err)
	}
	for in, code := range map[string]string{`{"fail":"1"}`: "boom", `{"panic":true}`: "panic", `nope`: "bad_input"} {
		var bad struct {
			Error Error `json:"error"`
		}
		if err := json.Unmarshal(DiscoverJSON([]byte(in)), &bad); err != nil || bad.Error.Code != code {
			t.Errorf("%s: %+v %v", in, bad, err)
		}
	}
}

func TestTestJSON(t *testing.T) {
	register(Plugin{})
	var out struct {
		OK    bool  `json:"ok"`
		Error Error `json:"error"`
	}
	if err := json.Unmarshal(TestJSON([]byte(`{}`)), &out); err != nil || out.OK || out.Error.Code != "test_not_implemented" {
		t.Fatalf("a plugin with no Test says so: %+v %v", out, err)
	}
	register(Plugin{Test: func(Settings) error { return nil }})
	out.Error = Error{}
	if err := json.Unmarshal(TestJSON([]byte(`{}`)), &out); err != nil || !out.OK {
		t.Fatalf("%+v %v", out, err)
	}
	register(Plugin{Test: func(Settings) error { return errors.New("plain") }})
	if err := json.Unmarshal(TestJSON([]byte(`{}`)), &out); err != nil || out.OK || out.Error.Code != "failed" || out.Error.Message != "plain" {
		t.Fatalf("an ordinary error: %+v %v", out, err)
	}
}

func TestSettingsHelpers(t *testing.T) {
	var s Settings
	if err := json.Unmarshal([]byte(`{"a":"x","n":3,"b":true,"s":"5","t":"true"}`), &s); err != nil {
		t.Fatal(err)
	}
	if s.String("a") != "x" || s.Int("n") != 3 || !s.Bool("b") || s.Int("s") != 5 || !s.Bool("t") || s.String("missing") != "" {
		t.Fatalf("%v", s)
	}
}

func TestGetJSONNative(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			http.Error(w, "x", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"n":1}`))
	}))
	defer srv.Close()
	var v struct{ N int }
	if err := GetJSON(srv.URL+"/ok", nil, &v); err != nil || v.N != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	var e *Error
	if err := GetJSON(srv.URL+"/bad", nil, &v); !errors.As(err, &e) || e.Code != "http_404" {
		t.Fatalf("%v", err)
	}
}

// In the module every number arrives as a float64; a plugin's own native test writes an int. Both
// read the same.
func TestSettingsReadIntsAndFloatsAlike(t *testing.T) {
	for _, v := range []any{8080, float64(8080), "8080"} {
		s := Settings{"port": v}
		if s.Int("port") != 8080 || s.String("port") != "8080" {
			t.Errorf("%T: Int %d, String %q", v, s.Int("port"), s.String("port"))
		}
	}
}
