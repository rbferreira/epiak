// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package offsite

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// SigV4 signing of a request, with the standard library only (spec 040). It signs every header
// the request carries plus Host, which is what S3 and every S3-compatible server verify.

const (
	sigAlgorithm = "AWS4-HMAC-SHA256"
	emptySHA256  = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

// credentials are the access key of an S3-compatible service.
type credentials struct {
	AccessKeyID     string
	SecretAccessKey string
}

// signOptions say how a request is signed.
type signOptions struct {
	Region  string
	Service string
	// S3 asks for the S3 flavour: the payload hash travels in x-amz-content-sha256 and the path is
	// encoded once, without normalizing it.
	S3 bool
}

// sign adds x-amz-date (and, for S3, x-amz-content-sha256) to req and sets its Authorization
// header. payloadHash is the lowercase hex SHA-256 of the body.
func sign(req *http.Request, c credentials, o signOptions, payloadHash string, now time.Time) {
	amzDate := now.UTC().Format("20060102T150405Z")
	day := amzDate[:8]
	req.Header.Set("X-Amz-Date", amzDate)
	if o.S3 {
		req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	}
	canonical, signed := canonicalRequest(req, o, payloadHash)
	scope := day + "/" + o.Region + "/" + o.Service + "/aws4_request"
	toSign := sigAlgorithm + "\n" + amzDate + "\n" + scope + "\n" + hexSHA256([]byte(canonical))
	sig := hex.EncodeToString(hmacSHA256(signingKey(c.SecretAccessKey, day, o.Region, o.Service), toSign))
	req.Header.Set("Authorization", sigAlgorithm+" Credential="+c.AccessKeyID+"/"+scope+
		", SignedHeaders="+signed+", Signature="+sig)
}

// canonicalRequest builds the string that is hashed and signed, and the list of signed headers.
func canonicalRequest(req *http.Request, o signOptions, payloadHash string) (string, string) {
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	headers := map[string]string{"host": host}
	for k, v := range req.Header {
		if strings.EqualFold(k, "Authorization") {
			continue
		}
		headers[strings.ToLower(k)] = strings.Join(trimAll(v), ",")
	}
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	sort.Strings(names)
	var ch strings.Builder
	for _, k := range names {
		ch.WriteString(k + ":" + headers[k] + "\n")
	}
	signed := strings.Join(names, ";")
	path := encodePath(req.URL.Path)
	if !o.S3 {
		path = encodePath(path) // other services encode a second time
	}
	return strings.Join([]string{req.Method, path, canonicalQuery(req.URL), ch.String(), signed, payloadHash}, "\n"), signed
}

func trimAll(vs []string) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = strings.Join(strings.Fields(v), " ")
	}
	return out
}

// canonicalQuery sorts the query by name and value, each encoded as SigV4 asks.
func canonicalQuery(u *url.URL) string {
	q := u.Query()
	var pairs []string
	for k, vs := range q {
		for _, v := range vs {
			pairs = append(pairs, encode(k)+"="+encode(v))
		}
	}
	sort.Strings(pairs)
	return strings.Join(pairs, "&")
}

// encodePath encodes every segment of a path, keeping the slashes.
func encodePath(p string) string {
	if p == "" {
		return "/"
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = encode(s)
	}
	return strings.Join(segs, "/")
}

// encode is the URI encoding of SigV4: everything except unreserved characters is %XX, uppercase.
func encode(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexDigits[c>>4])
		b.WriteByte(hexDigits[c&15])
	}
	return b.String()
}

func signingKey(secret, day, region, service string) []byte {
	k := hmacSHA256([]byte("AWS4"+secret), day)
	k = hmacSHA256(k, region)
	k = hmacSHA256(k, service)
	return hmacSHA256(k, "aws4_request")
}

func hmacSHA256(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

func hexSHA256(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
