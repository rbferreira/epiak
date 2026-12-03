// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package secrets

import (
	"strings"
	"testing"
)

func TestRedactOutput(t *testing.T) {
	for _, c := range []struct {
		in, gone, kept string
	}{
		{"-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n-----END OPENSSH PRIVATE KEY-----\nafter", "b3BlbnNzaC1rZXktdjEAAAAA", "after"},
		{"-----BEGIN RSA PRIVATE KEY-----\nMIIEpAIBAAKCAQEA (cut", "MIIEpAIBAAKCAQEA", "private key removed"},
		{"DB_PASSWORD=hunter2hunter2\nPORT=5432", "hunter2hunter2", "PORT=5432"},
		{"  password: s3cr3t-value", "s3cr3t-value", "password: "},
		{`{"api_key": "abcd1234efgh5678", "user": "alex"}`, "abcd1234efgh5678", `"user": "alex"`},
		{"export GITHUB_TOKEN=ghp_abcdefghijklmnopqrstuvwxyz0123456789", "ghp_abcdefghijklmnopqrstuvwxyz0123456789", "export"},
		{"Authorization: Bearer abcdefghijklmnop.qrstuv", "abcdefghijklmnop", "Authorization: Bearer"},
		{"url=https://alex:pa55word@db.example.com:5432/x", "pa55word", "db.example.com"},
		{"alex:$6$saltsalt$abcdefghijklmnopqrstuvwxyz0123456789:19000:0:99999:7:::", "abcdefghijklmnopqrstuvwxyz0123456789", "alex:"},
		{"AWS_ACCESS_KEY_ID AKIAABCDEFGHIJKLMNOP seen", "AKIAABCDEFGHIJKLMNOP", "seen"},
		{"client_secret='xyz-789-abc'", "xyz-789-abc", "client_secret="},
	} {
		got, n := RedactOutput(c.in)
		if strings.Contains(got, c.gone) || !strings.Contains(got, c.kept) || n == 0 {
			t.Errorf("RedactOutput(%q) = %q (%d)", c.in, got, n)
		}
	}
	for _, plain := range []string{
		"nginx.service - A high performance web server\n   Active: failed (Result: exit-code)",
		"Filesystem      Size  Used Avail Use% Mounted on\n/dev/sda1        20G   19G  1.0G  95% /",
		"bind() to 0.0.0.0:80 failed (98: Address already in use)",
		"token bucket refill 5",
	} {
		if got, n := RedactOutput(plain); got != plain || n != 0 {
			t.Errorf("RedactOutput(%q) = %q (%d): nothing to remove", plain, got, n)
		}
	}
}
