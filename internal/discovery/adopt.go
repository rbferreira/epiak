// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/rbferreira/epiak/internal/inventory"
)

// Adopted is the outcome for one device of "add as host".
type Adopted struct {
	ID    int64  `json:"id"`
	Host  string `json:"host,omitempty"`
	Error string `json:"error,omitempty" i18n:"code"` // a code the UI words
}

// Codes of Adopted.Error.
const (
	AdoptNotFound = "not_found"
	AdoptIsHost   = "discovery_already_host"
	AdoptFailed   = "discovery_adopt_failed"
)

var nonName = regexp.MustCompile(`[^a-z0-9._-]+`)

// HostName is the name a device's host gets: the first label of its first name, or ip-a-b-c-d.
func HostName(d Device) string {
	// A name a person wrote wins over what the network answered.
	label := d.Name
	if label == "" && len(d.Names) > 0 {
		label = d.Names[0]
	}
	if label != "" {
		first, _, _ := strings.Cut(strings.ToLower(label), ".")
		first = strings.Trim(nonName.ReplaceAllString(first, "-"), "-._")
		if inventory.ValidHostName(first) {
			return first
		}
	}
	return "ip-" + strings.ReplaceAll(d.Address, ".", "-")
}

// Adopt turns each device into a host with a ping check and the checks its open ports suggest. One
// device failing does not stop the others; the result says what happened to each. The caller
// applies the new configuration (a host made here is monitored once the engine reloads).
func (s *Store) Adopt(ctx context.Context, inv *inventory.Store, ids []int64) []Adopted {
	out := make([]Adopted, 0, len(ids))
	for _, id := range ids {
		a := Adopted{ID: id}
		d, err := s.GetDevice(ctx, id)
		switch {
		case errors.Is(err, ErrNotFound):
			a.Error = AdoptNotFound
		case err != nil:
			a.Error = AdoptFailed
		case d.Host != "":
			a.Error = AdoptIsHost
		default:
			a.Host, err = s.adoptOne(ctx, inv, d, nil, "")
			if err != nil {
				a.Host, a.Error = "", AdoptFailed
			}
		}
		out = append(out, a)
	}
	return out
}

// adoptOne makes the host of a device. A rule (nil for a person's click) adds its labels and its name
// as the label discovered_by, and pkg, if any, is set as the package of the host.
func (s *Store) adoptOne(ctx context.Context, inv *inventory.Store, d Device, rule *Rule, pkg string) (string, error) {
	base := HostName(d)
	labels := map[string]string{}
	ruleName := ""
	if rule != nil {
		for k, v := range rule.Labels {
			labels[k] = v
		}
		labels[RuleLabel] = rule.Name
		ruleName = rule.Name
	}
	var name string
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		var err error
		for n := 1; n <= 99; n++ {
			name = base
			if n > 1 {
				name = fmt.Sprintf("%s-%d", base, n)
			}
			if err = inv.CreateHostTx(ctx, tx, inventory.Host{Name: name, Address: d.Address, Labels: labels, DependsOn: []string{}}, true); !errors.Is(err, inventory.ErrNameTaken) {
				break
			}
		}
		if err != nil {
			return err
		}
		for _, sc := range d.Suggestion.Checks {
			c := inventory.Check{Host: name, Name: sc.Name, Type: sc.Type, Params: inventory.Params{Port: sc.Port},
				Severity: inventory.Medium, ConfirmS: inventory.DefaultConfirmS, Enabled: true, Flapping: true, MicroOutages: true, Reminders: true}
			if sc.Type == inventory.TypeTLS {
				c.Params.TLSSkipVerify = true // the certificate is checked for its expiry, by address
			}
			if _, err := inv.CreateCheckTx(ctx, tx, c, ""); err != nil {
				return err
			}
		}
		if pkg != "" {
			if err := inv.SetPackageTx(ctx, tx, name, &pkg, false); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE discovery_devices SET host_id = (SELECT id FROM hosts WHERE name = ?), adopted = 1, fresh = 0, rule = ? WHERE id = ?`, name, ruleName, d.ID)
		return err
	})
	return name, err
}
