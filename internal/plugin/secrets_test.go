// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

// TestAReplacedModuleGetsOnlyTheSecretsItDeclares: a module replaced by one that no longer asks for
// a secret is not given that secret, as it is not given a plain setting it no longer knows (#390).
func TestAReplacedModuleGetsOnlyTheSecretsItDeclares(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	database, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(database, clock.NewFake(time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)), sealer, filepath.Join(dir, "plugins"), quiet())

	// What a replaced module looks like stored: its new description asks for "token" only, and the
	// sealed secrets still hold the "password" the earlier module was given.
	desc, _ := json.Marshal(Describe{ABI: "1", Name: "nas", Version: "2.0.0", Title: "NAS",
		Settings: []SettingDef{{Key: "url", Type: TypeURL}, {Key: "token", Type: TypeSecret}}})
	raw, _ := json.Marshal(map[string]string{"token": "t-123", "password": "p-456"})
	sealed, err := sealer.Seal(raw, ad("nas"))
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO plugins (name, module_version, sha256, describe, secrets, created_at, updated_at)
			VALUES ('nas', '2.0.0', 'x', ?, ?, 'x', 'x')`, string(desc), sealed)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	c, plain, err := s.get(ctx, database.Read(), "nas")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.SecretsSet, []string{"token"}) {
		t.Errorf("secrets set: %v, want [token]", c.SecretsSet)
	}
	r, _ := s.resolve(c, plain) // the module file is absent here: only its secrets are looked at
	if _, ok := r.AllSettings()["password"]; ok || r.Secrets["token"] != "t-123" {
		t.Errorf("what the module would be given: %v", r.Secrets)
	}
}
