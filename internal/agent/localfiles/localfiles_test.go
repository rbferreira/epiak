// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package localfiles

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// tree makes <tmp>/etc/epiak/actions.d with safe modes and returns it and the rule for the test's
// own user, stopping at <tmp>/etc as a host stops at /etc.
func tree(t *testing.T) (string, Rule) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "etc", "epiak", "actions.d")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(root, "etc"), filepath.Join(root, "etc", "epiak"), dir} {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir, Rule{UID: os.Getuid(), Top: filepath.Join(root, "etc")}
}

func write(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil { // past the umask
		t.Fatal(err)
	}
}

const good = `
actions:
  restart-nginx:
    run: systemctl restart nginx
    timeout: 30s
checks:
  mail-queue:
    run: /usr/local/bin/count-mail-queue.sh
    every: 60s
    timeout: 20s
  disk-ok:
    run: test -w /var
    every: 15s
`

func TestLoadsAGoodFile(t *testing.T) {
	dir, rule := tree(t)
	write(t, filepath.Join(dir, "web.yaml"), good, 0o644)
	write(t, filepath.Join(dir, "README"), "not yaml, not read", 0o644)
	set := Load(dir, rule)
	if len(set.Files) != 1 || set.Files[0].State != agentproto.FileLoaded {
		t.Fatalf("files %+v", set.Files)
	}
	if c := set.Checks["mail-queue"]; c.Every != time.Minute || c.Timeout != 20*time.Second || c.Run != "/usr/local/bin/count-mail-queue.sh" {
		t.Errorf("mail-queue %+v", c)
	}
	if c := set.Checks["disk-ok"]; c.Timeout != 15*time.Second {
		t.Errorf("default timeout is the interval: %+v", c)
	}
	if a := set.Actions["restart-nginx"]; a.Timeout != 30*time.Second || a.Run != "systemctl restart nginx" {
		t.Errorf("action %+v", a)
	}
	f := set.Files[0]
	if len(f.Checks) != 2 || f.Checks[0].Name != "disk-ok" || f.Checks[1].EveryS != 60 || len(f.Actions) != 1 || f.Actions[0].TimeoutS != 30 {
		t.Errorf("report %+v", f)
	}
}

// TestPermissionRule: only files root alone can change are used (research R17).
func TestPermissionRule(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(t *testing.T, dir string, rule *Rule) string // returns the file
		want  string
	}{
		"group writable file": {func(t *testing.T, dir string, _ *Rule) string {
			p := filepath.Join(dir, "a.yaml")
			write(t, p, good, 0o664)
			return p
		}, "@group_writable|FILE"},
		"other writable file": {func(t *testing.T, dir string, _ *Rule) string {
			p := filepath.Join(dir, "a.yaml")
			write(t, p, good, 0o646)
			return p
		}, "@other_writable|FILE"},
		"writable directory": {func(t *testing.T, dir string, _ *Rule) string {
			p := filepath.Join(dir, "a.yaml")
			write(t, p, good, 0o644)
			if err := os.Chmod(dir, 0o775); err != nil {
				t.Fatal(err)
			}
			return p
		}, "@group_writable|DIR"},
		"writable parent": {func(t *testing.T, dir string, _ *Rule) string {
			p := filepath.Join(dir, "a.yaml")
			write(t, p, good, 0o644)
			if err := os.Chmod(filepath.Dir(dir), 0o757); err != nil {
				t.Fatal(err)
			}
			return p
		}, "@other_writable|PARENT"},
		"symbolic link": {func(t *testing.T, dir string, _ *Rule) string {
			target := filepath.Join(t.TempDir(), "real.yaml")
			write(t, target, good, 0o644)
			p := filepath.Join(dir, "a.yaml")
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
			return p
		}, "@symlink|FILE"},
		"another owner": {func(t *testing.T, dir string, rule *Rule) string {
			p := filepath.Join(dir, "a.yaml")
			write(t, p, good, 0o644)
			rule.UID = os.Getuid() + 1
			return p
		}, "@not_root|DIR"}, // the directory is checked first
	} {
		t.Run(name, func(t *testing.T) {
			dir, rule := tree(t)
			file := tc.setup(t, dir, &rule)
			set := Load(dir, rule)
			want := strings.NewReplacer("FILE", file, "DIR", dir, "PARENT", filepath.Dir(dir)).Replace(tc.want)
			if len(set.Files) != 1 || set.Files[0].State != agentproto.FileIgnored || set.Files[0].Reason != want {
				t.Errorf("files %+v, want reason %q", set.Files, want)
			}
			if len(set.Checks)+len(set.Actions) != 0 {
				t.Error("an ignored file still defined something")
			}
		})
	}
}

// TestBadFilesAreIgnoredWhole: one error ignores the whole file, with the reason.
func TestBadFilesAreIgnoredWhole(t *testing.T) {
	const fineAction = "actions:\n  fine:\n    run: true\n"
	const fineCheck = "checks:\n  fine:\n    run: true\n    every: 60s\n"
	for name, tc := range map[string]struct{ body, want string }{
		"syntax":         {fineAction + "checks: [", "@syntax|"},
		"unknown key":    {fineAction + "checks:\n  a:\n    run: x\n    every: 60s\n    evrey: 1m\n", "@syntax|"},
		"bad name":       {fineCheck + "actions:\n  Restart:\n    run: x\n", "@bad_name|Restart"},
		"no command":     {fineCheck + "actions:\n  a:\n    timeout: 5s\n", "@no_run|a"},
		"short interval": {fineAction + "checks:\n  a:\n    run: x\n    every: 5s\n", "@bad_every|a"},
		"long timeout":   {fineAction + "checks:\n  a:\n    run: x\n    every: 30s\n    timeout: 1m\n", "@bad_check_timeout|a"},
		"action timeout": {fineCheck + "actions:\n  a:\n    run: x\n    timeout: 2h\n", "@bad_action_timeout|a"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, rule := tree(t)
			write(t, filepath.Join(dir, "x.yaml"), tc.body, 0o644)
			set := Load(dir, rule)
			if len(set.Files) != 1 || !strings.HasPrefix(set.Files[0].Reason, tc.want) || len(set.Actions)+len(set.Checks) != 0 {
				t.Errorf("files %+v, want reason %q and nothing loaded", set.Files, tc.want)
			}
		})
	}
}

func TestDuplicateNameIgnoresTheLaterFile(t *testing.T) {
	dir, rule := tree(t)
	write(t, filepath.Join(dir, "a.yaml"), "actions:\n  hello:\n    run: echo a\n", 0o644)
	write(t, filepath.Join(dir, "b.yaml"), "actions:\n  hello:\n    run: echo b\n  other:\n    run: echo o\n", 0o644)
	write(t, filepath.Join(dir, "c.yaml"), "", 0o644) // empty: loaded, defines nothing
	set := Load(dir, rule)
	if len(set.Files) != 3 || set.Files[0].State != agentproto.FileLoaded || set.Files[2].State != agentproto.FileLoaded {
		t.Fatalf("files %+v", set.Files)
	}
	if set.Files[1].Reason != "@duplicate|hello|"+filepath.Join(dir, "a.yaml") {
		t.Errorf("reason %q", set.Files[1].Reason)
	}
	if set.Actions["hello"].Run != "echo a" || len(set.Actions) != 1 {
		t.Errorf("actions %+v", set.Actions)
	}
}

func TestMissingDirectoryDefinesNothing(t *testing.T) {
	set := Load(filepath.Join(t.TempDir(), "nope"), Rule{UID: os.Getuid(), Top: "/"})
	if set.Files == nil || len(set.Files) != 0 {
		t.Errorf("files %#v: want an empty list, which tells the server to remove what it had", set.Files)
	}
}

// TestWatchSeesAChange: a changed file is noticed without waiting for the periodic re-read.
func TestWatchSeesAChange(t *testing.T) {
	dir, _ := tree(t)
	var n atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); Watch(ctx, dir, time.Hour, func() { n.Add(1) }) }()
	time.Sleep(200 * time.Millisecond) // the watch is in place
	write(t, filepath.Join(dir, "a.yaml"), good, 0o644)
	deadline := time.Now().Add(5 * time.Second)
	for n.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if n.Load() == 0 {
		t.Error("the change was not seen")
	}
	if err := os.Chmod(filepath.Join(dir, "a.yaml"), 0o664); err != nil {
		t.Fatal(err)
	}
	before := n.Load()
	deadline = time.Now().Add(5 * time.Second)
	for n.Load() == before && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if n.Load() == before {
		t.Error("a permission change was not seen")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Error("Watch did not stop")
	}
}
