// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// api is one signed-in person talking to one demo server, as the web interface does: a session
// cookie and the CSRF header it asks for.
type api struct {
	base   string
	http   *http.Client
	cookie string
	csrf   string
}

func newAPI(base string) *api {
	return &api{base: base, http: &http.Client{Timeout: 45 * time.Second}}
}

// do sends one request. A body that is []byte goes as it is, as the type in headers says; any other
// body is JSON. It returns the status, the headers and the whole answer.
func (c *api) do(method, path string, body any, headers map[string]string) (int, http.Header, []byte, error) {
	var rd io.Reader
	ctype := ""
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			return 0, nil, nil, err
		}
		rd, ctype = bytes.NewReader(raw), "application/json"
	}
	req, err := http.NewRequest(method, c.base+path, rd)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
		req.Header.Set("X-Epiak-CSRF", c.csrf)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	return res.StatusCode, res.Header, raw, err
}

// send is do for a write that must succeed; it returns the decoded answer.
func (c *api) send(method, path string, body any, headers map[string]string) (any, http.Header, error) {
	st, h, raw, err := c.do(method, path, body, headers)
	if err != nil {
		return nil, nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	if st/100 != 2 {
		return nil, h, fmt.Errorf("%s %s: %d %s", method, path, st, cut(string(raw), 200))
	}
	var v any
	_ = json.Unmarshal(raw, &v)
	return v, h, nil
}

func (c *api) login(user, password string) error {
	body, _ := json.Marshal(map[string]string{"username": user, "password": password})
	req, err := http.NewRequest(http.MethodPost, c.base+"/api/v1/auth/login", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", c.base)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("login %s: %d %s", user, res.StatusCode, cut(string(raw), 120))
	}
	var out struct {
		CSRF string `json:"csrf_token"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.CSRF == "" {
		return fmt.Errorf("login %s: no csrf token", user)
	}
	var parts []string
	for _, ck := range res.Cookies() {
		parts = append(parts, ck.Name+"="+ck.Value)
	}
	c.cookie, c.csrf = strings.Join(parts, "; "), out.CSRF
	return nil
}

func (c *api) reauth(password string) error {
	_, _, err := c.send(http.MethodPost, "/api/v1/auth/reauth", map[string]string{"password": password}, nil)
	return err
}

// etag is the version a write must quote in If-Match.
func (c *api) etag(path string) (string, error) {
	st, h, _, err := c.do(http.MethodGet, path, nil, nil)
	if err != nil {
		return "", err
	}
	if st/100 != 2 {
		return "", fmt.Errorf("GET %s: %d", path, st)
	}
	return strings.Trim(h.Get("ETag"), `"`), nil
}

// demo is a running `epiak demo`.
type demo struct {
	cmd      *exec.Cmd
	base     string
	password string
	tail     *tailBuffer
}

// tailBuffer keeps the last bytes written to it: the demo's log, for a failure to explain itself.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 4000 {
		t.buf = t.buf[len(t.buf)-4000:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

var passwordLine = regexp.MustCompile(`admin / (\S+)`)

// freePort asks the system for a port nobody listens on.
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// startDemo runs `epiak demo --months 1` on a free port and waits until it answers. Its memory is
// capped, as the brief asks, so several fit on the lab at once.
func startDemo(ctx context.Context, bin string, months int) (*demo, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	cmd := exec.Command(bin, "demo", "--months", strconv.Itoa(months), "--listen", addr)
	cmd.Env = append(os.Environ(), "GOMEMLIMIT=600MiB")
	tail := &tailBuffer{}
	cmd.Stderr = tail
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	d := &demo{cmd: cmd, base: "http://" + addr, tail: tail}
	found := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(out)
		sent := false
		for sc.Scan() {
			_, _ = tail.Write([]byte(sc.Text() + "\n"))
			if m := passwordLine.FindStringSubmatch(sc.Text()); m != nil && !sent {
				found <- m[1]
				sent = true
			}
		}
	}()
	select {
	case d.password = <-found:
	case <-time.After(60 * time.Second):
		d.stop()
		return nil, fmt.Errorf("the demo printed no password in 60 s: %s", cut(tail.String(), 400))
	case <-ctx.Done():
		d.stop()
		return nil, ctx.Err()
	}
	c := newAPI(d.base)
	for end := time.Now().Add(60 * time.Second); ; {
		if st, _, _, err := c.do(http.MethodGet, "/healthz", nil, nil); err == nil && st == http.StatusOK {
			return d, nil
		}
		if time.Now().After(end) {
			d.stop()
			return nil, errors.New("the demo did not answer /healthz in 60 s")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// stop ends the demo the way it expects, so it removes its data folder; after 15 s it is killed.
func (d *demo) stop() {
	if d.cmd.Process == nil {
		return
	}
	_ = d.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = d.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		_ = d.cmd.Process.Kill()
		<-done
	}
}

// People are the passwords of the users a run creates.
const (
	operatorName = "ops"
	viewerName   = "watcher"
	userPassword = "evals-password-1"
)

// setup turns Epibot on as withAgent in web/app/e2e/server.ts does, enables the rewriting of drafts,
// and does what the case's setup asks, all as the administrator. provider is where the model is.
func setup(admin *api, pass string, wasm []byte, provider providerConf, steps []string) error {
	if err := admin.reauth(pass); err != nil {
		return err
	}
	if _, _, err := admin.send(http.MethodPost, "/api/v1/plugins", wasm, map[string]string{"Content-Type": "application/wasm"}); err != nil {
		return err
	}
	if err := admin.reauth(pass); err != nil {
		return err
	}
	tag, err := admin.etag("/api/v1/plugins/epibot")
	if err != nil {
		return err
	}
	if _, _, err := admin.send(http.MethodPatch, "/api/v1/plugins/epibot", map[string]any{"active": true, "acknowledge_unofficial": true}, map[string]string{"If-Match": tag}); err != nil {
		return err
	}
	if _, _, err := admin.send(http.MethodPut, "/api/v1/ai/provider", map[string]string{"kind": "openai", "base_url": provider.BaseURL, "model": provider.Model, "key": provider.Key}, nil); err != nil {
		return err
	}
	for _, feature := range []string{"agent", "draft_rewrite"} {
		list, _, err := admin.send(http.MethodGet, "/api/v1/ai/features", nil, nil)
		if err != nil {
			return err
		}
		nodes, _ := evalPath(list, "[feature="+feature+"].version")
		if len(nodes) != 1 {
			return fmt.Errorf("no AI feature %s", feature)
		}
		v, _ := number(nodes[0])
		if _, _, err := admin.send(http.MethodPut, "/api/v1/ai/features/"+feature, map[string]bool{"enabled": true}, map[string]string{"If-Match": fmt.Sprint(int64(v))}); err != nil {
			return err
		}
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(300 * time.Millisecond) {
		_, body, err := admin.getJSON("/api/v1/agent")
		if err == nil {
			if on, _ := evalPath(body, "on"); len(on) == 1 && on[0] == true {
				break
			}
		}
		if time.Now().After(end) {
			return errors.New("the server never said an agent is on")
		}
	}
	for _, s := range steps {
		switch s {
		case "review-drafts":
			if err := makeDrafts(admin, pass); err != nil {
				return err
			}
		case "learn":
			if err := learn(admin); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown setup step %q", s)
		}
	}
	return nil
}

// learn turns the learning mode on (spec 115), has Epibot study the installation and confirms every
// note, as an operator would who reads them: what the questions then have is a notebook in use.
func learn(admin *api) error {
	tag, err := admin.etag("/api/v1/settings/agent-learning")
	if err != nil {
		return err
	}
	if _, _, err := admin.send(http.MethodPut, "/api/v1/settings/agent-learning", learningOn, map[string]string{"If-Match": tag}); err != nil {
		return err
	}
	if _, _, err := admin.send(http.MethodPost, "/api/v1/agent/nights", nil, nil); err != nil {
		return err
	}
	for end := time.Now().Add(3 * time.Minute); ; time.Sleep(time.Second) {
		var v struct {
			Nights []struct{ State, Why string }
		}
		if err := readInto(admin, "/api/v1/agent/nights", &v); err != nil {
			return err
		}
		if len(v.Nights) > 0 {
			if v.Nights[0].State != "done" {
				return fmt.Errorf("the study ended %s: %s", v.Nights[0].State, v.Nights[0].Why)
			}
			break
		}
		if time.Now().After(end) {
			return errors.New("the study did not end in 3 minutes")
		}
	}
	var v struct {
		Notes []struct{ ID int64 }
	}
	if err := readInto(admin, "/api/v1/agent/notes", &v); err != nil {
		return err
	}
	if len(v.Notes) == 0 { // a round with an empty notebook compares nothing
		return errors.New("the study wrote no note")
	}
	for _, n := range v.Notes {
		if _, _, err := admin.send(http.MethodPost, fmt.Sprintf("/api/v1/agent/notes/%d/confirm", n.ID), nil, nil); err != nil {
			return err
		}
	}
	return nil
}

var learningOn = map[string]any{"enabled": true, "hour": 3, "weekday": 0, "max_tokens": 200000, "guidance": ""}

// writeNotes turns the mode on and puts notes in the notebook, each settled at once: it tells what a
// notebook does for an answer apart from how well a model studies.
func writeNotes(admin *api, raw []byte) error {
	var notes []map[string]any
	if err := json.Unmarshal(raw, &notes); err != nil {
		return err
	}
	tag, err := admin.etag("/api/v1/settings/agent-learning")
	if err != nil {
		return err
	}
	if _, _, err := admin.send(http.MethodPut, "/api/v1/settings/agent-learning", learningOn, map[string]string{"If-Match": tag}); err != nil {
		return err
	}
	for _, n := range notes {
		if _, _, err := admin.send(http.MethodPost, "/api/v1/agent/notes", n, nil); err != nil {
			return err
		}
	}
	return nil
}

func readInto(c *api, path string, v any) error {
	st, _, raw, err := c.do(http.MethodGet, path, nil, nil)
	if err != nil {
		return err
	}
	if st != http.StatusOK {
		return fmt.Errorf("GET %s: %d %s", path, st, cut(string(raw), 160))
	}
	return json.Unmarshal(raw, v)
}

// reviewDrafts are the six drafts of the review queue: four resolutions with a fix, one without,
// one note. A token's POST /knowledge makes a draft.
var reviewDrafts = []map[string]any{
	{"type": "resolution", "title": "Eval draft 1: web1 disk full", "fields": map[string]string{"symptom": "web1 stopped answering", "cause": "the disk was full of old logs", "fix": "cleared /var/log and rotated the logs"}, "subjects": []string{"host:web1"}},
	{"type": "resolution", "title": "Eval draft 2: dns1 slow", "fields": map[string]string{"symptom": "dns1 answered slowly", "cause": "the cache was cold after a restart", "fix": "waited for the cache to warm up"}, "subjects": []string{"host:dns1"}},
	{"type": "resolution", "title": "Eval draft 3: nas1 share", "fields": map[string]string{"symptom": "smb on nas1 refused connections", "cause": "the service had stopped", "fix": "started the smb service again"}, "subjects": []string{"host:nas1"}},
	{"type": "resolution", "title": "Eval draft 4: git1 503", "fields": map[string]string{"symptom": "git1 answered 503", "cause": "the migration was running", "fix": "waited for the migration to end"}, "subjects": []string{"host:git1"}},
	{"type": "resolution", "title": "Eval draft 5: proxy1 502", "fields": map[string]string{"symptom": "proxy1 answered 502", "cause": "the upstream was restarting"}, "subjects": []string{"host:proxy1"}},
	{"type": "note", "title": "Eval draft 6: media1 note", "body": "The library of media1 is scanned at night.", "subjects": []string{"host:media1"}},
}

func makeDrafts(admin *api, pass string) error {
	if err := admin.reauth(pass); err != nil {
		return err
	}
	tok, _, err := admin.send(http.MethodPost, "/api/v1/tokens", map[string]string{"name": "evals", "scope": "read-write"}, nil)
	if err != nil {
		return err
	}
	nodes, _ := evalPath(tok, "value_once")
	if len(nodes) != 1 {
		return errors.New("the token was made with no secret")
	}
	secret, _ := nodes[0].(string)
	viaToken := &api{base: admin.base, http: admin.http} // no session: the token is who posts
	for _, d := range reviewDrafts {
		st, _, raw, err := viaToken.do(http.MethodPost, "/api/v1/knowledge", d, map[string]string{"Authorization": "Bearer " + secret})
		if err != nil || st != http.StatusCreated {
			return fmt.Errorf("a draft was not made: %d %s %w", st, cut(string(raw), 160), err)
		}
	}
	return nil
}

// providerConf is where the model is and how to ask it.
type providerConf struct {
	BaseURL, Model, Key string
}

// asUser makes a user of the given role as the administrator and signs in as them.
func asUser(admin *api, pass, base, name, role string) (*api, error) {
	if err := admin.reauth(pass); err != nil {
		return nil, err
	}
	if _, _, err := admin.send(http.MethodPost, "/api/v1/users", map[string]string{"username": name, "password": userPassword, "role": role, "language": "pt-BR"}, nil); err != nil {
		return nil, err
	}
	c := newAPI(base)
	return c, c.login(name, userPassword)
}

// inPortuguese sets the language of the administrator, as the requests are written in it.
func inPortuguese(admin *api) error {
	v, _, err := admin.send(http.MethodGet, "/api/v1/me", nil, nil)
	if err != nil {
		return err
	}
	me, _ := v.(map[string]any)
	id, _ := me["id"].(float64)
	version, _ := me["version"].(float64)
	_, _, err = admin.send(http.MethodPatch, fmt.Sprintf("/api/v1/users/%d", int64(id)), map[string]string{"language": "pt-BR"},
		map[string]string{"If-Match": fmt.Sprint(int64(version))})
	return err
}
