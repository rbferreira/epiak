// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"slices"
	"testing"

	"github.com/rbferreira/epiak/internal/settings"
)

// TestHistoryRetentionImport: a file that leaves the history retention out changes nothing, as
// every other setting; 0 follows the total retention; and an export always says which (#371).
func TestHistoryRetentionImport(t *testing.T) {
	ninety, thirty, zero := int64(90), int64(30), int64(0)
	cur := settings.Settings{HistoryRetentionDays: &ninety}

	got, fields := applySettings(cur, FileSettings{RawRetentionDays: &thirty})
	if got.HistoryRetentionDays == nil || *got.HistoryRetentionDays != 90 || slices.Contains(fields, "history_retention_days") {
		t.Errorf("a file without it changed the history retention: %v %v", got.HistoryRetentionDays, fields)
	}
	got, fields = applySettings(cur, FileSettings{HistoryRetentionDays: &zero})
	if got.HistoryRetentionDays != nil || !slices.Contains(fields, "history_retention_days") {
		t.Errorf("0 does not follow the total retention: %v %v", got.HistoryRetentionDays, fields)
	}
	got, _ = applySettings(settings.Settings{}, FileSettings{HistoryRetentionDays: &ninety})
	if got.HistoryRetentionDays == nil || *got.HistoryRetentionDays != 90 {
		t.Errorf("a number was not taken: %v", got.HistoryRetentionDays)
	}
	if v := historyDays(nil); v == nil || *v != 0 {
		t.Errorf("an export of 'follow the total' writes %v, want 0", v)
	}
	if v := historyDays(&ninety); v == nil || *v != 90 {
		t.Errorf("an export of 90 writes %v", v)
	}
}
