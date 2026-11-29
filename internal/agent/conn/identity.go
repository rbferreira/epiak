// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package conn

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// Files of the agent's identity in its state directory (data-model.md).
const (
	keyFile  = "agent.key"
	certFile = "agent.crt"
	caFile   = "ca.crt"
	// bundleFile holds the three in one file, so that one rename replaces the whole identity: a
	// crash leaves the old set or the new one, never a key and a certificate that do not match.
	// When present it wins; the three files above are still written after it, for a rollback to
	// the release that only knows them.
	bundleFile = "identity.pem"
)

// The file system calls of saveIdentity, replaceable so a test can fail any one of them.
var (
	writeTemp  = os.WriteFile
	renameFile = os.Rename
)

// ErrEnrollmentRefused means the server refused the token: unknown, used or expired.
var ErrEnrollmentRefused = errors.New("enrollment refused: ask Epiak for a new install command")

// Enroll generates the host's key, exchanges token and a certificate request for a certificate,
// and writes key, certificate and CA to stateDir (research R3). pin, when set, is the
// sha256//<base64> hash of the server certificate's public key from the install command; without
// it the system roots verify the server. It returns the host name the server enrolled.
func Enroll(ctx context.Context, serverURL, token, pin, stateDir, version, arch string) (string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	csr, err := newCSR(key)
	if err != nil {
		return "", err
	}
	body, _ := json.Marshal(agentproto.EnrollRequest{Token: token, CSR: csr, Version: version, Arch: arch})
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: pinned(pin)}}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(serverURL, "/")+agentproto.PathEnroll, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("enroll: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized {
		return "", ErrEnrollmentRefused
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("enroll: server answered %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var cert agentproto.Certificate
	if err := json.Unmarshal(raw, &cert); err != nil {
		return "", fmt.Errorf("enroll: %w", err)
	}
	if err := saveIdentity(stateDir, key, cert); err != nil {
		return "", err
	}
	return cert.Host, nil
}

// pinned returns a client configuration that accepts the server only by its public key's hash;
// with no pin, normal verification.
func pinned(pin string) *tls.Config {
	if pin == "" {
		return &tls.Config{MinVersion: tls.VersionTLS12}
	}
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // replaced by the pin check below, as curl --pinnedpubkey -k does
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("no server certificate")
			}
			sum := sha256.Sum256(cs.PeerCertificates[0].RawSubjectPublicKeyInfo)
			if "sha256//"+base64.StdEncoding.EncodeToString(sum[:]) != pin {
				return errors.New("the server's key does not match the pin of the install command")
			}
			return nil
		},
	}
}

func newCSR(key *ecdsa.PrivateKey) (string, error) {
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})), nil
}

// saveIdentity writes key, certificate and CA as one file replaced by a single rename, then
// mirrors them into the three files an earlier release reads. A failure at any step leaves an
// identity loadIdentity can load: the previous one before the rename, the new one after it.
func saveIdentity(dir string, key *ecdsa.PrivateKey, cert agentproto.Certificate) error {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	var bundle []byte
	bundle = append(bundle, keyPEM...)
	bundle = append(bundle, []byte(cert.Certificate)...)
	// The CA's certificate is marked, to tell it from the agent's.
	caBlock, _ := pem.Decode([]byte(cert.CA))
	if caBlock == nil {
		return errors.New("the server sent no CA certificate")
	}
	caBlock.Headers = map[string]string{"Role": "ca"}
	bundle = append(bundle, pem.EncodeToMemory(caBlock)...)
	if err := writeFile(filepath.Join(dir, bundleFile), bundle); err != nil {
		return err
	}
	// Earlier release's layout. The bundle already holds the identity and wins when loading, so
	// a failure here costs only the rollback to that release.
	for name, data := range map[string][]byte{keyFile: keyPEM, certFile: []byte(cert.Certificate), caFile: []byte(cert.CA)} {
		if err := writeFile(filepath.Join(dir, name), data); err != nil {
			return err
		}
	}
	return nil
}

func writeFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := writeTemp(tmp, data, 0o600); err != nil {
		return err
	}
	return renameFile(tmp, path)
}

// identity is the loaded key pair and CA.
type identity struct {
	pair  tls.Certificate
	leaf  *x509.Certificate
	roots *x509.CertPool
}

func loadIdentity(dir string) (*identity, error) {
	id, err := loadBundle(filepath.Join(dir, bundleFile))
	legacy, lerr := loadFiles(dir)
	switch {
	case err == nil && lerr == nil:
		// Both load: the newer certificate wins. After a rollback to the release that knows only the
		// three files, a renewal there leaves the bundle behind with a serial the server refuses.
		if legacy.leaf.NotBefore.After(id.leaf.NotBefore) {
			return legacy, nil
		}
		return id, nil
	case err == nil:
		return id, nil
	case lerr == nil:
		return legacy, nil
	case errors.Is(err, os.ErrNotExist):
		return nil, lerr
	}
	return nil, err
}

// loadBundle reads identity.pem: the key, the agent's certificate and the CA's, in that order.
func loadBundle(path string) (*identity, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var keyPEM, certPEM, caPEM []byte
	for {
		var block *pem.Block
		block, raw = pem.Decode(raw)
		if block == nil {
			break
		}
		encoded := pem.EncodeToMemory(&pem.Block{Type: block.Type, Bytes: block.Bytes})
		switch {
		case block.Type == "PRIVATE KEY":
			keyPEM = encoded
		case block.Type == "CERTIFICATE" && block.Headers["Role"] == "ca":
			caPEM = encoded
		case block.Type == "CERTIFICATE":
			certPEM = encoded
		}
	}
	if keyPEM == nil || certPEM == nil || caPEM == nil {
		return nil, fmt.Errorf("%s: incomplete", path)
	}
	return build(certPEM, keyPEM, caPEM)
}

// loadFiles reads the three files of the earlier layout.
func loadFiles(dir string) (*identity, error) {
	certPEM, err := os.ReadFile(filepath.Join(dir, certFile))
	if err != nil {
		return nil, fmt.Errorf("the agent is not enrolled (%w); run the install command again", err)
	}
	keyPEM, err := os.ReadFile(filepath.Join(dir, keyFile))
	if err != nil {
		return nil, fmt.Errorf("the agent is not enrolled (%w); run the install command again", err)
	}
	ca, err := os.ReadFile(filepath.Join(dir, caFile))
	if err != nil {
		return nil, err
	}
	return build(certPEM, keyPEM, ca)
}

func build(certPEM, keyPEM, caPEM []byte) (*identity, error) {
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("the agent is not enrolled (%w); run the install command again", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("the CA certificate is not PEM")
	}
	return &identity{pair: pair, leaf: pair.Leaf, roots: roots}, nil
}
