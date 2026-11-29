// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package pluginsign

import "crypto/ed25519"

// officialPublicKey is the project's Ed25519 public key, as the base64 of its 32 bytes. It is EMPTY
// on purpose (spec 067): no project key exists yet, so every plugin is unofficial. To make plugins
// official, generate the key outside the repository, keep the private half out of it, put the
// public half here and release; a plugin signed with tools/signplugin is then official. Rotating
// the key needs a release (ADR-0017).
const officialPublicKey = ""

// OfficialKey returns the embedded project key, or nil when none is embedded.
func OfficialKey() (ed25519.PublicKey, error) {
	if officialPublicKey == "" {
		return nil, nil
	}
	return ParsePublicKey(officialPublicKey)
}
