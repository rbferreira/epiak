// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/settings"
	"github.com/rbferreira/epiak/internal/targets"
	"github.com/rbferreira/epiak/internal/thresholds"
)

const botToken = "123456:abcdefghijklmnopqrstuvwxyz0123"

// newMonitoringService is a service with every spec 002 store, and one package threshold.
func newMonitoringService(t *testing.T) *Service {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC))
	inv := inventory.New(d, clk, sealer)
	s := &Service{DB: d, Targets: targets.New(d, clk, sealer), Settings: settings.New(d, clk, sealer, filepath.Join(dir, "backups")),
		Inventory: inv, Windows: inventory.NewWindows(inv, func() *time.Location { return time.UTC }),
		Thresholds: thresholds.NewStore(d, clk), Channels: notify.NewStore(d, clk, sealer)}
	if err := s.Thresholds.Define(ctx, thresholds.Definition{Package: "linux", Name: "Disk usage", Expr: "disk_used_percent",
		Op: ">", Unit: thresholds.Percent, Value: 90, ForS: 300, Severity: inventory.High}); err != nil {
		t.Fatal(err)
	}
	return s
}

// populate configures one of everything.
func populate(t *testing.T, s *Service) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.Inventory.CreateHost(ctx, inventory.Host{Name: "router", Address: "192.0.2.1"}, true)
	must(err)
	_, err = s.Inventory.CreateHost(ctx, inventory.Host{Name: "web1", Address: "192.0.2.10", DependsOn: []string{"router"},
		Labels: map[string]string{"role": "web"}}, true)
	must(err)
	site, err := s.Inventory.CreateCheck(ctx, inventory.Check{Host: "web1", Name: "site", Type: inventory.TypeHTTP, Enabled: true,
		ConfirmS: 60, Flapping: true, MicroOutages: true, Reminders: true,
		Params: inventory.Params{URL: "https://web1.example.com/", AuthKind: "bearer"}}, "check-token-value")
	must(err)
	_, err = s.Inventory.CreateCheck(ctx, inventory.Check{Name: "upstream", Type: inventory.TypeDNS, Enabled: true, ConfirmS: 60, RecoverS: 90,
		Flapping: true, MicroOutages: true, Reminders: true, DependsOn: []string{"router"},
		Params: inventory.Params{Name: "example.com"}}, "")
	must(err)
	th, _ := s.Thresholds.List(ctx)
	th[0].Value = 85
	_, err = s.Thresholds.Update(ctx, th[0])
	must(err)
	_, err = s.Windows.Create(ctx, inventory.Window{Object: site.Key(), Kind: inventory.MaintWeekly, Weekdays: []string{"sun"},
		LocalStart: "02:00", DurationS: 3600, CreatedBy: "alexander"})
	must(err)
	_, _, err = s.Channels.Create(ctx, notify.Channel{Name: "ops", Kind: notify.Telegram, ChatID: "-1001", Language: "pt-BR", Enabled: true}, botToken)
	must(err)
	_, _, err = s.Channels.Create(ctx, notify.Channel{Name: "hook", Kind: notify.Webhook, URL: "https://hooks.example.com/e", Enabled: true}, "")
	must(err)
	must(s.Inventory.SetLabelColor(ctx, inventory.LabelColor{Key: "role", Value: "web", Color: "violet"}))
}

func TestMonitoringExportAndRoundTrip(t *testing.T) {
	s := newMonitoringService(t)
	populate(t, s)
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	for _, want := range []string{"web1:", "depends_on:", "- router", "site:", "secret: checks/web1/site/auth", "upstream:",
		"recover_s: 90", "linux/Disk usage:", "value: 85", "object: check:web1/site", "ops:", "secret: channels/ops/token", "hook:", "label_colors:", "role=web: violet"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "recover_s:") != 1 { // only the check that sets it; 0 is left out
		t.Errorf("recover_s in the export: %s", out)
	}
	for _, never := range []string{"check-token-value", botToken} {
		if strings.Contains(out, never) {
			t.Errorf("export contains a secret %q", never)
		}
	}
	if d, err := s.Preview(ctx, raw, true); err != nil || !empty(d) {
		t.Fatalf("round trip: %+v %v", d, err)
	}

	// Into a fresh installation: secrets are asked for, then everything is created at once.
	fresh := newMonitoringService(t)
	d, err := fresh.Preview(ctx, raw, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(d.MissingSecrets, ",") != "checks/web1/site/auth,channels/ops/token" {
		t.Errorf("missing secrets: %v", d.MissingSecrets)
	}
	// A value replaces the placeholder map ({secret: <name>}).
	withSecrets := []byte(regexp.MustCompile(`secret:\n\s+secret: checks/web1/site/auth`).ReplaceAllString(out, "secret: new-check-token"))
	withSecrets = regexp.MustCompile(`secret:\n\s+secret: channels/ops/token`).ReplaceAll(withSecrets, []byte("secret: "+botToken))
	d, err = fresh.Preview(ctx, withSecrets, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Apply(ctx, withSecrets, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	web1, err := fresh.Inventory.GetHost(ctx, "web1")
	if err != nil || len(web1.DependsOn) != 1 || web1.HostCheck == nil || *web1.HostCheck != "ping" || web1.Labels["role"] != "web" {
		t.Errorf("web1 after import: %+v %v", web1, err)
	}
	if cs, _ := fresh.Inventory.LabelColors(ctx); len(cs) != 1 || cs[0] != (inventory.LabelColor{Key: "role", Value: "web", Color: "violet"}) {
		t.Errorf("label colours after import: %+v", cs)
	}
	if ws, _ := fresh.Windows.List(ctx); len(ws) != 1 || !strings.HasPrefix(ws[0].Object, "check:") {
		t.Errorf("windows: %+v", ws)
	}
	if th, _ := fresh.Thresholds.List(ctx); th[0].Value != 85 {
		t.Errorf("threshold: %+v", th)
	}
	again, _ := fresh.Export(ctx)
	if d, err := fresh.Preview(ctx, again, true); err != nil || !empty(d) {
		t.Errorf("after import, a second round trip: %+v %v", d, err)
	}
}

// TestImportedHostGetsItsPing is FR-002 for configuration files: a new host with no checks key
// gets the API's ping check; `checks: {}` means none, and an export writes it.
// TestCheckMovedElsewhereAsksForItsSecret: a file that sends an authenticated check to another
// endpoint without its secret lists the secret as missing in the preview, since the stored one goes
// only where it was typed for, instead of a clean preview and a refused Apply (#683).
func TestCheckMovedElsewhereAsksForItsSecret(t *testing.T) {
	s := newMonitoringService(t)
	populate(t, s)
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	moved := strings.Replace(string(raw), "https://web1.example.com/", "https://web2.example.com/", 1)
	d, err := s.Preview(ctx, []byte(moved), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(d.MissingSecrets, ",") != "checks/web1/site/auth" {
		t.Errorf("missing secrets: %v", d.MissingSecrets)
	}
}

// TestRemoveMissingTakesBothOfTwoEqualWindows: two identical maintenance windows missing from the
// file are both removed, not one of them twice (#684).
func TestRemoveMissingTakesBothOfTwoEqualWindows(t *testing.T) {
	s := newMonitoringService(t)
	populate(t, s)
	ws, err := s.Windows.List(ctx)
	if err != nil || len(ws) != 1 {
		t.Fatalf("windows: %v %v", ws, err)
	}
	twin := ws[0]
	twin.ID, twin.Version = 0, 0
	if _, err := s.Windows.Create(ctx, twin); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	none := regexp.MustCompile(`(?m)^maintenance:\n(?:[ -].*\n)*`).ReplaceAll(raw, []byte("maintenance: []\n"))
	d, err := s.Preview(ctx, none, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(ctx, none, true, d.Hash); err != nil {
		t.Fatal(err)
	}
	if ws, err := s.Windows.List(ctx); err != nil || len(ws) != 0 {
		t.Errorf("windows left: %+v %v", ws, err)
	}
}

func TestImportedHostGetsItsPing(t *testing.T) {
	s := newMonitoringService(t)
	file := []byte("apiVersion: epiak/v1\nkind: Configuration\nhosts:\n" +
		"  auto:\n    address: 192.0.2.40\n" +
		"  bare:\n    address: 192.0.2.41\n    checks: {}\n")
	d, err := s.Preview(ctx, file, false)
	if err != nil {
		t.Fatal(err)
	}
	var added []string
	for _, c := range d.Added {
		added = append(added, c.Kind+":"+c.Name)
	}
	if strings.Join(added, ",") != "host:auto,host:bare,check:auto/ping" {
		t.Errorf("preview: %v", added)
	}
	if _, err := s.Apply(ctx, file, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Inventory.CreateHost(ctx, inventory.Host{Name: "api", Address: "192.0.2.42"}, true); err != nil {
		t.Fatal(err)
	}
	auto, _ := s.Inventory.GetHost(ctx, "auto")
	if auto.HostCheck == nil || *auto.HostCheck != "ping" {
		t.Errorf("auto: %+v", auto)
	}
	imported, _ := s.Inventory.ListChecks(ctx, "auto")
	viaAPI, _ := s.Inventory.ListChecks(ctx, "api")
	if len(imported) != 1 || len(viaAPI) != 1 {
		t.Fatalf("checks: %+v %+v", imported, viaAPI)
	}
	same := func(c inventory.Check) string { // what the user configures, without ids and host
		return fmt.Sprintf("%s %s %+v %d %d %d %s %v %v %v %v %v", c.Name, c.Type, c.Params, c.IntervalS, c.TimeoutS,
			c.ConfirmS, c.Severity, c.Flapping, c.MicroOutages, c.Reminders, c.DependsOn, c.Enabled)
	}
	if same(imported[0]) != same(viaAPI[0]) {
		t.Errorf("imported ping %s\nAPI ping      %s", same(imported[0]), same(viaAPI[0]))
	}
	if bare, _ := s.Inventory.GetHost(ctx, "bare"); bare.HostCheck != nil {
		t.Errorf("bare has a host check")
	}
	if cs, _ := s.Inventory.ListChecks(ctx, "bare"); len(cs) != 0 {
		t.Errorf("bare checks: %+v", cs)
	}

	// The export says "none" explicitly, so a fresh installation keeps it that way.
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`bare:\n\s+address: 192.0.2.41\n\s+checks: \{\}`).Match(raw) {
		t.Errorf("export of a host without checks:\n%s", raw)
	}
	fresh := newMonitoringService(t)
	d, err = fresh.Preview(ctx, raw, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Apply(ctx, raw, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	if cs, _ := fresh.Inventory.ListChecks(ctx, "bare"); len(cs) != 0 {
		t.Errorf("bare after the move: %+v", cs)
	}
	again, _ := fresh.Export(ctx)
	if d, err := fresh.Preview(ctx, again, true); err != nil || !empty(d) {
		t.Errorf("second round trip: %+v %v", d, err)
	}
}

func TestMonitoringEditsAndRemovals(t *testing.T) {
	s := newMonitoringService(t)
	populate(t, s)
	edited := edit(t, s, func(f *File) {
		f.Hosts["web1"].Address = "192.0.2.11"
		delete(f.Checks, "upstream")
		f.Hosts["db1"] = &FileHost{Address: "192.0.2.20", DependsOn: []string{"web1"}, HostCheck: "ping",
			Checks: map[string]*FileCheck{"ping": {Type: "ping"}}}
	})
	d, err := s.Preview(ctx, edited, true)
	if err != nil {
		t.Fatal(err)
	}
	var added, changed, removed []string
	for _, c := range d.Added {
		added = append(added, c.Kind+":"+c.Name)
	}
	for _, c := range d.Changed {
		changed = append(changed, c.Kind+":"+c.Name+strings.Join(c.Fields, "+"))
	}
	for _, c := range d.Removed {
		removed = append(removed, c.Kind+":"+c.Name)
	}
	if strings.Join(added, ",") != "host:db1,check:db1/ping" || strings.Join(changed, ",") != "host:web1address" ||
		strings.Join(removed, ",") != "check:upstream" {
		t.Errorf("diff: added %v changed %v removed %v", added, changed, removed)
	}
	if _, err := s.Apply(ctx, edited, true, d.Hash); err != nil {
		t.Fatal(err)
	}
	if h, _ := s.Inventory.GetHost(ctx, "db1"); h.HostCheck == nil || h.DependsOn[0] != "web1" {
		t.Errorf("db1: %+v", h)
	}
	// A cycle in the file changes nothing.
	cyclic := edit(t, s, func(f *File) { f.Hosts["router"].DependsOn = []string{"db1"} })
	if _, err := s.Preview(ctx, cyclic, false); err != nil {
		t.Fatal(err) // the cycle is only known while applying: hosts refer to each other
	}
	d, _ = s.Preview(ctx, cyclic, false)
	if _, err := s.Apply(ctx, cyclic, false, d.Hash); !errors.Is(err, ErrValidation) {
		t.Errorf("cycle: %v", err)
	}
	if r, _ := s.Inventory.GetHost(ctx, "router"); len(r.DependsOn) != 0 {
		t.Errorf("a refused import changed router: %v", r.DependsOn)
	}
}

// The colour of a label travels in the file (spec 021): added, changed, and removed only when the
// import removes what the file lacks; a colour outside the palette is refused.
func TestLabelColorsInTheFile(t *testing.T) {
	s := newMonitoringService(t)
	const head = "apiVersion: epiak/v1\nkind: Configuration\n"
	apply := func(doc string, removeMissing bool) (Diff, error) {
		t.Helper()
		raw := []byte(head + doc)
		d, err := s.Preview(ctx, raw, removeMissing)
		if err != nil {
			return d, err
		}
		return s.Apply(ctx, raw, removeMissing, d.Hash)
	}
	list := func() string {
		cs, _ := s.Inventory.LabelColors(ctx)
		var out []string
		for _, c := range cs {
			out = append(out, c.Key+"="+c.Value+":"+c.Color)
		}
		return strings.Join(out, ",")
	}
	d, err := apply("label_colors:\n  env=prod: violet\n  env=dev: teal\n", false)
	if err != nil || len(d.Added) != 2 || d.Added[0].Kind != "label_color" {
		t.Fatalf("add: %+v %v", d, err)
	}
	if list() != "env=dev:teal,env=prod:violet" {
		t.Errorf("after add: %s", list())
	}
	d, err = apply("label_colors:\n  env=prod: blue\n  env=dev: teal\n", false)
	if err != nil || len(d.Changed) != 1 || d.Changed[0].Name != "env=prod" {
		t.Fatalf("change: %+v %v", d, err)
	}
	// Left out of the file: kept unless the import removes what is missing.
	if _, err := apply("label_colors:\n  env=prod: blue\n", false); err != nil || list() != "env=dev:teal,env=prod:blue" {
		t.Errorf("kept: %s %v", list(), err)
	}
	d, err = apply("label_colors:\n  env=prod: blue\n", true)
	if err != nil || len(d.Removed) != 1 || list() != "env=prod:blue" {
		t.Errorf("removed: %+v %s %v", d, list(), err)
	}
	for name, doc := range map[string]string{
		"colour": "label_colors:\n  env=prod: red\n",
		"key":    "label_colors:\n  my-key=x: blue\n",
		"no =":   "label_colors:\n  env: blue\n",
	} {
		if _, err := s.Preview(ctx, []byte(head+doc), false); !errors.Is(err, ErrValidation) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Routing (spec 060) travels in the file: exported, imported on a fresh server with the same
// result, left alone by a file that omits it, and cleared only when the import removes what the
// file lacks; a rule naming a channel the file does not have is refused.
func TestRoutingInTheFile(t *testing.T) {
	s := newMonitoringService(t)
	const head = "apiVersion: epiak/v1\nkind: Configuration\n"
	apply := func(svc *Service, doc string, removeMissing bool) (Diff, error) {
		t.Helper()
		raw := []byte(head + doc)
		d, err := svc.Preview(ctx, raw, removeMissing)
		if err != nil {
			return d, err
		}
		return svc.Apply(ctx, raw, removeMissing, d.Hash)
	}
	const doc = `channels:
  ops:
    kind: webhook
    language: en
    url: https://hooks.example.com/ops
  mail:
    kind: webhook
    language: en
    url: https://hooks.example.com/mail
routing:
  rules:
    - severities: [critical]
      labels: {env: prod}
      on_call: [weekly]
    - channels: [mail]
  schedules:
    weekly:
      timezone: America/Sao_Paulo
      weekday: 1
      handover: "09:00"
      starts_on: "2026-11-02"
      members:
        - channels: [ops]
        - channels: [mail]
`
	d, err := apply(s, doc, false)
	if err != nil || !slices.ContainsFunc(d.Added, func(c Change) bool { return c.Kind == "channel" }) || !slices.ContainsFunc(d.Changed, func(c Change) bool { return c.Kind == "routing" }) {
		t.Fatalf("import: %+v %v", d, err)
	}
	rt, err := s.Channels.Routing(ctx)
	if err != nil || len(rt.Rules) != 2 || rt.Rules[0].OnCall[0] != "weekly" || len(rt.Schedules) != 1 || len(rt.Schedules[0].Members) != 2 {
		t.Fatalf("stored: %+v %v", rt, err)
	}
	// The same file again changes nothing.
	if d, err := apply(s, doc, false); err != nil || len(d.Changed)+len(d.Added)+len(d.Removed) != 0 {
		t.Errorf("second import: %+v %v", d, err)
	}
	// Exported, and read into a fresh server, it is the same routing.
	out, err := s.Export(ctx)
	if err != nil || !strings.Contains(string(out), "routing:") || !strings.Contains(string(out), "weekly:") {
		t.Fatalf("export: %v\n%s", err, out)
	}
	fresh := newMonitoringService(t)
	if _, err := fresh.Preview(ctx, out, false); err != nil {
		t.Fatal(err)
	}
	if _, err := apply(fresh, strings.TrimPrefix(string(out), head), false); err != nil {
		t.Fatal(err)
	}
	again, _ := fresh.Channels.Routing(ctx)
	if !reflect.DeepEqual(again, rt) {
		t.Errorf("round trip:\n%+v\n%+v", again, rt)
	}
	// A file without the key leaves it; removing what the file lacks clears it.
	if _, err := apply(s, "channels: {}\n", false); err != nil {
		t.Fatal(err)
	}
	if rt, _ := s.Channels.Routing(ctx); len(rt.Rules) != 2 {
		t.Errorf("a file without routing changed it: %+v", rt)
	}
	// A rule that names a channel nobody has is refused, and nothing changes.
	if _, err := apply(s, "routing:\n  rules:\n    - channels: [nope]\n", false); !errors.Is(err, ErrValidation) {
		t.Errorf("unknown channel: %v", err)
	}
	if rt, _ := s.Channels.Routing(ctx); len(rt.Rules) != 2 {
		t.Errorf("a refused import changed the rules: %+v", rt)
	}
	if d, err := apply(s, doc, true); err != nil || len(d.Removed) != 0 {
		t.Errorf("same file, removing what is missing: %+v %v", d, err)
	}
	if _, err := apply(s, "channels:\n  mail:\n    kind: webhook\n    language: en\n    url: https://hooks.example.com/mail\n", true); err != nil {
		t.Fatal(err)
	}
	if rt, _ := s.Channels.Routing(ctx); len(rt.Rules)+len(rt.Schedules) != 0 {
		t.Errorf("not cleared: %+v", rt)
	}
}

// Spec 051: dependencies on checks round-trip in the file form, and import in dependency order.
func TestDependenciesOnChecksInTheFile(t *testing.T) {
	s := newMonitoringService(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.Inventory.CreateHost(ctx, inventory.Host{Name: "db1", Address: "192.0.2.5"}, true)
	must(err)
	_, err = s.Inventory.CreateHost(ctx, inventory.Host{Name: "app1", Address: "192.0.2.6"}, true)
	must(err)
	sql, err := s.Inventory.CreateCheck(ctx, inventory.Check{Host: "db1", Name: "sql", Type: inventory.TypeTCP, Enabled: true,
		ConfirmS: 60, Flapping: true, MicroOutages: true, Reminders: true, Params: inventory.Params{Port: 5432}}, "")
	must(err)
	// "aaa" sorts before "sql": the import must still create sql first.
	_, err = s.Inventory.CreateCheck(ctx, inventory.Check{Host: "app1", Name: "aaa", Type: inventory.TypeTCP, Enabled: true,
		ConfirmS: 60, Flapping: true, MicroOutages: true, Reminders: true, Params: inventory.Params{Port: 443},
		DependsOn: []string{sql.Key()}}, "")
	must(err)
	h, err := s.Inventory.GetHost(ctx, "app1")
	must(err)
	h.DependsOn = []string{sql.Key()}
	_, err = s.Inventory.UpdateHost(ctx, h)
	must(err)

	raw, err := s.Export(ctx)
	must(err)
	if !strings.Contains(string(raw), "- check:db1/sql") {
		t.Errorf("export lacks the file form:\n%s", raw)
	}
	if d, err := s.Preview(ctx, raw, true); err != nil || !empty(d) {
		t.Fatalf("round trip: %+v %v", d, err)
	}
	fresh := newMonitoringService(t)
	d, err := fresh.Preview(ctx, raw, false)
	must(err)
	if _, err := fresh.Apply(ctx, raw, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	cs, _ := fresh.Inventory.ListChecks(ctx, "app1")
	var aaa inventory.Check
	for _, c := range cs {
		if c.Name == "aaa" {
			aaa = c
		}
	}
	got, _ := fresh.Inventory.ListChecks(ctx, "db1")
	var want string
	for _, c := range got {
		if c.Name == "sql" {
			want = c.Key()
		}
	}
	if len(aaa.DependsOn) != 1 || aaa.DependsOn[0] != want {
		t.Errorf("imported check depends on %v, want %s", aaa.DependsOn, want)
	}
	if h, _ := fresh.Inventory.GetHost(ctx, "app1"); len(h.DependsOn) != 1 || h.DependsOn[0] != want {
		t.Errorf("imported host depends on %v, want %s", h.DependsOn, want)
	}
	again, _ := fresh.Export(ctx)
	if d, err := fresh.Preview(ctx, again, true); err != nil || !empty(d) {
		t.Errorf("second round trip: %+v %v", d, err)
	}
}
