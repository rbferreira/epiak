// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/server"
)

// healthURL is the address `epiak healthcheck` asks: this machine, on the port Epiak listens on,
// at the server's health path.
func healthURL(listen string, insecureHTTP bool) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		host, port = "", "8443"
	}
	scheme := "https"
	if insecureHTTP {
		scheme = "http"
	}
	return scheme + "://" + net.JoinHostPort(thisMachine(host), port) + server.HealthPath
}

// thisMachine is the host a client on this machine asks for a server that listens on host: one
// that listens on every interface ("", 0.0.0.0, ::) is asked on the loopback.
func thisMachine(host string) string {
	if host == "" || host == "0.0.0.0" || host == "::" {
		return "127.0.0.1"
	}
	return host
}

// healthcheck is `epiak healthcheck`, for container health checks in an image that has no shell
// and no curl (spec 029): it asks the running server's health path, which answers 200 only while
// the incident engine ticks and the database reads, and passes the server's reason on otherwise.
// The certificate is not checked: the question is only whether this machine's server works.
func healthcheck(cfg config) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL(cfg.listen, cfg.insecureHTTP), nil)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec // a local liveness probe, see above
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		reason, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return fmt.Errorf("answered %d: %s", resp.StatusCode, strings.TrimSpace(string(reason)))
	}
	return nil
}
