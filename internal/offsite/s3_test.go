// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package offsite

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testBucket = "epiak-backups"
	testKeyID  = "AKIAEXAMPLEKEYID"
	testSecret = "example-secret-access-key"
)

// fakeS3 is a small S3-compatible server, path style, that checks every request's signature and
// payload hash the way a real one does.
type fakeS3 struct {
	*httptest.Server
	mu       sync.Mutex
	objects  map[string][]byte
	failPuts bool // answers 403 AccessDenied to every PUT
	pageSize int
	puts     int
}

func newFakeS3(t *testing.T) *fakeS3 {
	t.Helper()
	f := &fakeS3{objects: map[string][]byte{}, pageSize: 2}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeS3) names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for k := range f.objects {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func deny(w http.ResponseWriter, status int, code, msg string) {
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<?xml version="1.0"?><Error><Code>%s</Code><Message>%s</Message></Error>`, code, msg)
}

func (f *fakeS3) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	// The payload hash the client declared must be the body's.
	sum := sha256.Sum256(body)
	if r.Header.Get("X-Amz-Content-Sha256") != hex.EncodeToString(sum[:]) {
		deny(w, 400, "XAmzContentSHA256Mismatch", "the declared hash is not the body's")
		return
	}
	// Rebuild the signature from what arrived and compare it.
	at, err := time.Parse("20060102T150405Z", r.Header.Get("X-Amz-Date"))
	if err != nil {
		deny(w, 403, "AccessDenied", "no date")
		return
	}
	check, _ := http.NewRequest(r.Method, "http://"+r.Host+r.URL.RequestURI(), nil)
	for k, v := range r.Header {
		if k != "Authorization" && k != "X-Amz-Date" && k != "X-Amz-Content-Sha256" && k != "User-Agent" &&
			k != "Accept-Encoding" && k != "Content-Length" {
			check.Header[k] = v
		}
	}
	sign(check, credentials{testKeyID, testSecret}, signOptions{Region: "eu-test-1", Service: "s3", S3: true},
		r.Header.Get("X-Amz-Content-Sha256"), at)
	if got, want := r.Header.Get("Authorization"), check.Header.Get("Authorization"); got != want {
		deny(w, 403, "SignatureDoesNotMatch", "the signature does not match")
		return
	}
	prefix := "/" + testBucket + "/"
	switch {
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, prefix):
		if f.failPuts {
			deny(w, 403, "AccessDenied", "the key may not write here")
			return
		}
		f.mu.Lock()
		f.objects[strings.TrimPrefix(r.URL.Path, prefix)] = body
		f.puts++
		f.mu.Unlock()
		w.WriteHeader(200)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, prefix):
		f.mu.Lock()
		delete(f.objects, strings.TrimPrefix(r.URL.Path, prefix))
		f.mu.Unlock()
		w.WriteHeader(204)
	case r.Method == http.MethodGet && r.URL.Path == "/"+testBucket:
		f.list(w, r.URL.Query())
	default:
		deny(w, 404, "NoSuchKey", "not here")
	}
}

type listResult struct {
	XMLName               xml.Name `xml:"ListBucketResult"`
	Contents              []struct{ Key string }
	IsTruncated           bool
	NextContinuationToken string
}

func (f *fakeS3) list(w http.ResponseWriter, q url.Values) {
	var keys []string
	for _, k := range f.names() {
		if strings.HasPrefix(k, q.Get("prefix")) {
			keys = append(keys, k)
		}
	}
	start, _ := strconv.Atoi(q.Get("continuation-token"))
	end := min(start+f.pageSize, len(keys))
	res := listResult{IsTruncated: end < len(keys)}
	for _, k := range keys[start:end] {
		res.Contents = append(res.Contents, struct{ Key string }{k})
	}
	if res.IsTruncated {
		res.NextContinuationToken = strconv.Itoa(end)
	}
	_ = xml.NewEncoder(w).Encode(res)
}

func (f *fakeS3) target(prefix string) *s3Target {
	return newS3(S3{Endpoint: f.URL, Region: "eu-test-1", Bucket: testBucket, Prefix: prefix, AccessKeyID: testKeyID, PathStyle: true},
		testSecret, time.Now)
}

var bg = context.Background()

func TestS3PutNamesDelete(t *testing.T) {
	f := newFakeS3(t)
	tg := f.target("epiak/prod")
	body := bytes.Repeat([]byte("backup bytes "), 1000)
	if err := tg.Put(bg, "epiak-automatic-20261114T120000Z.epiak-backup", bytes.NewReader(body), int64(len(body))); err != nil {
		t.Fatal(err)
	}
	if got := f.names(); len(got) != 1 || got[0] != "epiak/prod/epiak-automatic-20261114T120000Z.epiak-backup" {
		t.Fatalf("objects = %v", got)
	}
	if !bytes.Equal(f.objects["epiak/prod/epiak-automatic-20261114T120000Z.epiak-backup"], body) {
		t.Error("the stored bytes differ from the file")
	}
	// Names follows continuation tokens and ignores what is outside the prefix.
	for i := 1; i <= 4; i++ {
		_ = tg.Put(bg, fmt.Sprintf("epiak-manual-%d.epiak-backup", i), strings.NewReader("x"), 1)
	}
	_ = newFakeS3Put(f, "other/file")
	names, err := tg.Names(bg)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 5 {
		t.Errorf("Names = %v, want 5 files under the prefix", names)
	}
	if err := tg.Delete(bg, "epiak-manual-1.epiak-backup"); err != nil {
		t.Fatal(err)
	}
	if err := tg.Delete(bg, "never-there"); err != nil {
		t.Errorf("deleting a missing object: %v", err)
	}
	if got := len(f.names()); got != 5 { // 4 under the prefix + other/file
		t.Errorf("%d objects after delete, want 5: %v", got, f.names())
	}
}

func newFakeS3Put(f *fakeS3, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = []byte("x")
	return nil
}

func TestS3RejectsAWrongSecretWithTheServicesWords(t *testing.T) {
	f := newFakeS3(t)
	tg := newS3(S3{Endpoint: f.URL, Region: "eu-test-1", Bucket: testBucket, AccessKeyID: testKeyID, PathStyle: true}, "wrong-secret", time.Now)
	err := tg.Put(bg, "a.epiak-backup", strings.NewReader("x"), 1)
	if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "SignatureDoesNotMatch") {
		t.Fatalf("err = %v, want the service's 403 SignatureDoesNotMatch", err)
	}
	if strings.Contains(err.Error(), "wrong-secret") || strings.Contains(err.Error(), f.URL) {
		t.Errorf("the error leaks the secret or the address: %v", err)
	}
}

func TestS3RefusesAFileBeyondOneUpload(t *testing.T) {
	f := newFakeS3(t)
	err := f.target("").Put(bg, "big", strings.NewReader("x"), MaxSinglePut+1)
	if err == nil || !strings.Contains(err.Error(), "5 GiB") {
		t.Fatalf("err = %v", err)
	}
	if f.puts != 0 {
		t.Error("nothing should have been sent")
	}
}

func TestS3URLStyles(t *testing.T) {
	for _, tc := range []struct {
		style bool
		key   string
		want  string
	}{
		{true, "p/a.bin", "https://s3.example.com/epiak-backups/p/a.bin"},
		{false, "p/a.bin", "https://epiak-backups.s3.example.com/p/a.bin"},
		{true, "", "https://s3.example.com/epiak-backups"},
		{false, "", "https://epiak-backups.s3.example.com/"},
	} {
		tg := newS3(S3{Endpoint: "https://s3.example.com", Bucket: testBucket, PathStyle: tc.style}, "s", time.Now)
		u, err := tg.url(tc.key, nil)
		if err != nil || u.String() != tc.want {
			t.Errorf("style %v key %q: %v %v, want %s", tc.style, tc.key, u, err, tc.want)
		}
	}
}
