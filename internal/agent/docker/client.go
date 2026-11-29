// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The engine API versions the client speaks: at least 1.41 (Docker 20.10, the compatibility API
// of Podman 3 and later), and no newer than maxAPI, whose answers the projections below were
// written against. A daemon whose oldest version is past maxAPI is spoken to in that version.
const (
	minAPI = "1.41"
	maxAPI = "1.47"
)

// requestTimeout bounds every call to the engine.
const requestTimeout = 2 * time.Second

// Answer caps: an answer past them is an error, never a partial read.
const (
	smallAnswer   = 64 << 10
	inspectAnswer = 1 << 20
	listAnswer    = 8 << 20
	eventsAnswer  = 4 << 20
)

// errNotAllowed means a path outside the allow-list: the client never sends it.
var errNotAllowed = errors.New("docker: path not allowed")

// containerID is the form of a full engine id, Docker's and Podman's alike.
var containerID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// libpodAPI is the version in the one Podman-only path, which carries its own version prefix.
const libpodAPI = "4.0.0"

// libpodInspectPath is the only libpod (Podman's native API) path the client may send: the
// inspect of one container, whose State has StoppedByUser (spec 081 amendment, FR-004).
var libpodInspectPath = regexp.MustCompile(`^/v[0-9]+(\.[0-9]+)*/libpod/containers/[0-9a-f]{64}/json$`)

// allowed is the whole of what the agent may ask the engine (spec 081, FR-004): five read-only
// paths, the fifth only of Podman. Nothing here starts, stops, execs, attaches or changes anything,
// and the client has no way to send a method other than GET.
func allowed(path string) bool {
	switch path {
	case "/version", "/containers/json", "/events":
		return true
	}
	if libpodInspectPath.MatchString(path) {
		return true
	}
	id, ok := strings.CutPrefix(path, "/containers/")
	if !ok {
		return false
	}
	id, ok = strings.CutSuffix(id, "/json")
	return ok && containerID.MatchString(id)
}

// client is a GET-only client of an engine's unix socket.
type client struct {
	socket string
	http   *http.Client
	api    string // the version spoken, set by negotiate
}

func newClient(socket string) *client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		DisableCompression: true,
		MaxIdleConns:       1,
		IdleConnTimeout:    30 * time.Second,
	}
	return &client{socket: socket, http: &http.Client{Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("docker: redirect refused") }}}
}

// get asks path with query and decodes the answer into v. path is checked against the allow-list
// before anything is sent.
func (c *client) get(ctx context.Context, path string, query url.Values, limit int64, v any) error {
	body, err := c.open(ctx, path, query, limit)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	if err := json.NewDecoder(body).Decode(v); err != nil {
		return fmt.Errorf("docker: %s: %w", path, err)
	}
	return nil
}

// open sends the request and returns the body, capped at limit.
func (c *client) open(ctx context.Context, path string, query url.Values, limit int64) (io.ReadCloser, error) {
	if !allowed(path) {
		return nil, fmt.Errorf("%w: %s", errNotAllowed, path)
	}
	u := "http://engine"
	if c.api != "" && path != "/version" && !libpodInspectPath.MatchString(path) {
		u += "/v" + c.api
	}
	u += path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	resp, err := c.http.Do(req) //nolint:bodyclose // closed by the capped reader returned, or below
	if err != nil {
		cancel()
		return nil, fmt.Errorf("docker: %s: %w", path, err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("docker: %s: %s", path, resp.Status)
	}
	return &capped{r: io.LimitReader(resp.Body, limit+1), limit: limit, close: func() error {
		cancel()
		return resp.Body.Close()
	}}, nil
}

// capped fails a read that goes past its limit instead of cutting the answer short.
type capped struct {
	r     io.Reader
	n     int64
	limit int64
	close func() error
}

func (c *capped) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.n > c.limit {
		return n, errors.New("docker: answer too large")
	}
	return n, err
}

func (c *capped) Close() error { return c.close() }

// version is the projection of GET /version.
type version struct {
	Version       string `json:"Version"`
	APIVersion    string `json:"ApiVersion"`
	MinAPIVersion string `json:"MinAPIVersion"`
	Components    []struct {
		Name    string `json:"Name"`
		Version string `json:"Version"`
	} `json:"Components"`
}

// podman reports whether the engine is Podman's compatibility API.
func (v version) podman() bool {
	for _, c := range v.Components {
		if strings.Contains(strings.ToLower(c.Name), "podman") {
			return true
		}
	}
	return false
}

// podmanVersion is the version of Podman's engine, from its "Podman Engine" component (the top
// level Version when the component is missing). ok is false when it is not Podman or unreadable.
func (v version) podmanVersion() (major, minor int, ok bool) {
	if !v.podman() {
		return 0, 0, false
	}
	s := v.Version
	for _, c := range v.Components {
		if strings.Contains(strings.ToLower(c.Name), "podman engine") && c.Version != "" {
			s = c.Version
		}
	}
	s = strings.TrimPrefix(s, "v")
	a, rest, _ := strings.Cut(s, ".")
	b, _, _ := strings.Cut(rest, ".")
	x, err1 := strconv.Atoi(a)
	y, err2 := strconv.Atoi(b)
	return x, y, err1 == nil && err2 == nil
}

// stoppedByUserKnown reports whether this Podman's inspect has State.StoppedByUser, which Podman
// added in 4.7 (absent from 4.6.0, present in 4.7.0). Before it a false means nothing.
func (v version) stoppedByUserKnown() bool {
	major, minor, ok := v.podmanVersion()
	return ok && (major > 4 || major == 4 && minor >= 7)
}

// negotiate asks the engine's version and settles the API version spoken.
func (c *client) negotiate(ctx context.Context) (version, error) {
	var v version
	if err := c.get(ctx, "/version", nil, smallAnswer, &v); err != nil {
		return v, err
	}
	if v.APIVersion == "" || apiLess(v.APIVersion, minAPI) {
		return v, fmt.Errorf("docker: engine API %q is older than %s (Docker 20.10)", v.APIVersion, minAPI)
	}
	api := maxAPI
	if apiLess(v.APIVersion, api) {
		api = v.APIVersion
	}
	if v.MinAPIVersion != "" && apiLess(api, v.MinAPIVersion) {
		api = v.MinAPIVersion
	}
	c.api = api
	return v, nil
}

// apiLess compares API versions "1.41" and "1.47" by their numbers.
func apiLess(a, b string) bool {
	am, an := apiParts(a)
	bm, bn := apiParts(b)
	if am != bm {
		return am < bm
	}
	return an < bn
}

func apiParts(v string) (int, int) {
	major, minor, _ := strings.Cut(v, ".")
	x, _ := strconv.Atoi(major)
	y, _ := strconv.Atoi(minor)
	return x, y
}
