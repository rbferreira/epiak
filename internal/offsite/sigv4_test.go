// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package offsite

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// The vectors are the ones AWS publishes: the get-vanilla case of the Signature Version 4 test
// suite, and the "GET Object" and "PUT Object" examples of the S3 documentation
// (Authenticating Requests: Using the Authorization Header).
func TestSignAgainstPublishedVectors(t *testing.T) {
	const exampleKey = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	tests := []struct {
		name    string
		method  string
		url     string
		headers map[string]string
		creds   credentials
		opts    signOptions
		payload string
		at      time.Time
		want    string
	}{
		{
			name: "get-vanilla", method: "GET", url: "https://example.amazonaws.com/",
			creds:   credentials{"AKIDEXAMPLE", "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"},
			opts:    signOptions{Region: "us-east-1", Service: "service"},
			payload: emptySHA256,
			at:      time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC),
			want: "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, " +
				"SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31",
		},
		{
			name: "s3 get object with a range", method: "GET", url: "https://examplebucket.s3.amazonaws.com/test.txt",
			headers: map[string]string{"Range": "bytes=0-9"},
			creds:   credentials{"AKIAIOSFODNN7EXAMPLE", exampleKey},
			opts:    signOptions{Region: "us-east-1", Service: "s3", S3: true},
			payload: emptySHA256,
			at:      time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC),
			want: "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, " +
				"SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, " +
				"Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41",
		},
		{
			name: "s3 put object with a path to encode", method: "PUT", url: "https://examplebucket.s3.amazonaws.com/test$file.text",
			headers: map[string]string{"Date": "Fri, 24 May 2013 00:00:00 GMT", "X-Amz-Storage-Class": "REDUCED_REDUNDANCY"},
			creds:   credentials{"AKIAIOSFODNN7EXAMPLE", exampleKey},
			opts:    signOptions{Region: "us-east-1", Service: "s3", S3: true},
			payload: "44ce7dd67c959e0d3524ffac1771dfbba87d2b6b4b4e99e42034a8b803f8b072",
			at:      time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC),
			want: "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, " +
				"SignedHeaders=date;host;x-amz-content-sha256;x-amz-date;x-amz-storage-class, " +
				"Signature=98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(tc.method, tc.url, nil)
			if err != nil {
				t.Fatal(err)
			}
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			sign(req, tc.creds, tc.opts, tc.payload, tc.at)
			if got := req.Header.Get("Authorization"); got != tc.want {
				t.Errorf("Authorization:\n got %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestEncode(t *testing.T) {
	for in, want := range map[string]string{
		"AZaz09-_.~": "AZaz09-_.~",
		"a b":        "a%20b",
		"$":          "%24",
		"é":          "%C3%A9",
		"a/b":        "a%2Fb",
	} {
		if got := encode(in); got != want {
			t.Errorf("encode(%q) = %q, want %q", in, got, want)
		}
	}
	if got := encodePath("/a b/c$d"); got != "/a%20b/c%24d" {
		t.Errorf("encodePath = %q", got)
	}
}

func TestCanonicalQuerySortsAndEncodes(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://x.example.com/?prefix=a%2Fb&list-type=2&continuation-token=a+b", nil)
	got := canonicalQuery(req.URL)
	want := "continuation-token=a%20b&list-type=2&prefix=a%2Fb"
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if strings.Contains(got, "+") {
		t.Error("a plus sign must be encoded")
	}
}
