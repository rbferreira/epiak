// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// crashChildEnv makes the test binary act as the writer process that gets killed.
const crashChildEnv = "EPIAK_DB_CRASH_CHILD"

// TestMain lets the test binary run as the crash test's child: it commits transactions
// forever and prints the number of each one after its commit returns.
func TestMain(m *testing.M) {
	if path := os.Getenv(crashChildEnv); path != "" {
		crashChild(path)
		return
	}
	os.Exit(m.Run())
}

func crashChild(path string) {
	d, err := Open(context.Background(), path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for i := 1; ; i++ {
		err := d.Write(context.Background(), func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO audit_log (at, actor_kind, actor_name, action) VALUES (?, 'system', 'crash-test', ?)`,
				time.Now().UTC().Format(time.RFC3339Nano), strconv.Itoa(i))
			return err
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(i)
	}
}

// TestCommittedSurvivesKill kills a writer mid-stream: every transaction it reported as
// committed must be in the reopened database, and the database must pass an integrity check
// (ADR-0007). A process kill does not lose the OS page cache, so this proves the WAL and
// transaction handling; power loss itself is covered by synchronous=FULL.
func TestCommittedSurvivesKill(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a child process")
	}
	path := filepath.Join(t.TempDir(), "epiak.db")
	for round := range 3 {
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), crashChildEnv+"="+path)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		lines := bufio.NewScanner(out)
		last := 0
		for lines.Scan() {
			n, err := strconv.Atoi(lines.Text())
			if err != nil {
				t.Fatalf("child output %q", lines.Text())
			}
			last = n
			if last == 200 {
				break
			}
		}
		if err := cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		_ = cmd.Wait()
		if last < 200 {
			t.Fatalf("round %d: child stopped after %d commits", round, last)
		}

		d, err := Open(context.Background(), path)
		if err != nil {
			t.Fatalf("round %d: reopen: %v", round, err)
		}
		var check string
		if err := d.Read().QueryRow(`PRAGMA integrity_check`).Scan(&check); err != nil || check != "ok" {
			t.Fatalf("round %d: integrity_check = %q, err %v", round, check, err)
		}
		var rows int
		if err := d.Read().QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		// Each round's child restarts its numbering, so the total grows by at least 200 per round.
		if rows < (round+1)*200 {
			t.Fatalf("round %d: %d rows after the kill, want at least %d", round, rows, (round+1)*200)
		}
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
