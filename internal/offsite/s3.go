// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package offsite

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// s3Target talks to an S3-compatible service with a small SigV4 client: one PUT per file, LIST
// and DELETE for retention. No SDK (spec 040, FR-003).
type s3Target struct {
	cfg    S3
	creds  credentials
	client *http.Client
	now    func() time.Time
}

func newS3(cfg S3, secret string, now func() time.Time) *s3Target {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	tr.ResponseHeaderTimeout = 5 * time.Minute // the service answers after it has the whole body
	return &s3Target{cfg: cfg, creds: credentials{cfg.AccessKeyID, secret}, client: &http.Client{Transport: tr}, now: now}
}

// key is the object key of name.
func (t *s3Target) key(name string) string {
	if t.cfg.Prefix == "" {
		return name
	}
	return t.cfg.Prefix + "/" + name
}

// url builds the address of key (empty: the bucket) with query.
func (t *s3Target) url(key string, query url.Values) (*url.URL, error) {
	u, err := url.Parse(t.cfg.Endpoint)
	if err != nil {
		return nil, err
	}
	if t.cfg.PathStyle {
		u.Path = "/" + t.cfg.Bucket
		if key != "" {
			u.Path += "/" + key
		}
	} else {
		u.Host = t.cfg.Bucket + "." + u.Host
		u.Path = "/" + key
	}
	u.RawQuery = query.Encode()
	return u, nil
}

func (t *s3Target) do(ctx context.Context, method string, u *url.URL, body io.Reader, size int64, payloadHash string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.ContentLength = size
	}
	sign(req, t.creds, signOptions{Region: t.cfg.Region, Service: "s3", S3: true}, payloadHash, t.now())
	return t.client.Do(req)
}

// Put uploads src in one PUT. The service shows the object only when it is complete.
func (t *s3Target) Put(ctx context.Context, name string, src io.ReadSeeker, size int64) error {
	if size > MaxSinglePut {
		return fmt.Errorf("the backup is %d bytes, more than one S3 upload carries (5 GiB)", size)
	}
	h := sha256.New()
	if _, err := io.Copy(h, src); err != nil {
		return err
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return err
	}
	u, err := t.url(t.key(name), nil)
	if err != nil {
		return err
	}
	resp, err := t.do(ctx, http.MethodPut, u, src, size, hex.EncodeToString(h.Sum(nil)))
	if err != nil {
		return cleanNetErr(err)
	}
	defer func() { _ = resp.Body.Close() }() // expect closes it too; closing twice is harmless
	return expect(resp, http.StatusOK)
}

// Names lists the object names under the prefix, following continuation tokens.
func (t *s3Target) Names(ctx context.Context) ([]string, error) {
	prefix := ""
	if t.cfg.Prefix != "" {
		prefix = t.cfg.Prefix + "/"
	}
	var names []string
	token := ""
	for {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		u, err := t.url("", q)
		if err != nil {
			return nil, err
		}
		resp, err := t.do(ctx, http.MethodGet, u, nil, 0, emptySHA256)
		if err != nil {
			return nil, cleanNetErr(err)
		}
		var page struct {
			Contents              []struct{ Key string }
			IsTruncated           bool
			NextContinuationToken string
		}
		err = readXML(resp, &page)
		_ = resp.Body.Close() // readXML closes it too; closing twice is harmless
		if err != nil {
			return nil, err
		}
		for _, c := range page.Contents {
			if n := strings.TrimPrefix(c.Key, prefix); n != "" && !strings.Contains(n, "/") {
				names = append(names, n)
			}
		}
		if !page.IsTruncated || page.NextContinuationToken == "" {
			return names, nil
		}
		token = page.NextContinuationToken
	}
}

// Delete removes one object. An object already gone is not an error.
func (t *s3Target) Delete(ctx context.Context, name string) error {
	u, err := t.url(t.key(name), nil)
	if err != nil {
		return err
	}
	resp, err := t.do(ctx, http.MethodDelete, u, nil, 0, emptySHA256)
	if err != nil {
		return cleanNetErr(err)
	}
	if resp.StatusCode == http.StatusNotFound {
		_ = resp.Body.Close()
		return nil
	}
	return expect(resp, http.StatusNoContent, http.StatusOK)
}

// Close does nothing: each request opens its own connection state.
func (t *s3Target) Close() error {
	t.client.CloseIdleConnections()
	return nil
}

// expect closes resp and returns nil when its status is one of the wanted, or the service's error.
func expect(resp *http.Response, ok ...int) error {
	defer func() { _ = resp.Body.Close() }()
	for _, s := range ok {
		if resp.StatusCode == s {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			return nil
		}
	}
	return serviceError(resp)
}

func readXML(resp *http.Response, v any) error {
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return serviceError(resp)
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(v); err != nil {
		return fmt.Errorf("the answer to the listing was not understood: %w", err)
	}
	return nil
}

// serviceError describes a refusal by the service: its status and, when it sent one, its error
// code and message. Neither holds a secret.
func serviceError(resp *http.Response) error {
	var e struct {
		Code    string
		Message string
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	_ = xml.Unmarshal(body, &e)
	msg := fmt.Sprintf("the service answered HTTP %d", resp.StatusCode)
	if e.Code != "" {
		msg += ", " + e.Code
	}
	if e.Message != "" {
		msg += ": " + clip(e.Message, 200)
	}
	return errors.New(msg)
}

// cleanNetErr drops the request URL from a network error: the message is shown to people.
func cleanNetErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s: %w", ue.Op, ue.Err)
	}
	return err
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
