// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
)

// TestBurstIsCountedBeforeVerifying (spec 082, SC-007): a burst of concurrent wrong logins gets at
// most the free attempts verified; every other attempt is refused as throttled.
func TestBurstIsCountedBeforeVerifying(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var wrong, throttled, other int
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := s.Login(ctx, DefaultAdminName, "wrong-password!", "192.0.2.9")
			var th *ThrottledError
			mu.Lock()
			defer mu.Unlock()
			switch {
			case errors.Is(err, ErrInvalidCredentials):
				wrong++
			case errors.As(err, &th):
				throttled++
			default:
				other++
			}
		}()
	}
	wg.Wait()
	if wrong > freeAttempts || wrong+throttled != 50 || other != 0 {
		t.Errorf("verified %d, throttled %d, other %d", wrong, throttled, other)
	}
}

// TestDeviceSurvivesSomeoneElsesFailures (spec 082, SC-007): failures from other addresses lock the
// account's key, not a browser that signed in before; that browser's own failures still count, and
// an expired or another user's device cookie is no exemption.
func TestDeviceSurvivesSomeoneElsesFailures(t *testing.T) {
	s, clk := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	in, err := s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword, Source: "192.0.2.1"})
	if err != nil || in.Device == "" {
		t.Fatalf("first sign-in: %+v %v", in, err)
	}
	for i := range 100 {
		_, _ = s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: "wrong-password!", Source: fmt.Sprintf("198.51.100.%d", i)})
	}
	var th *ThrottledError
	if _, err := s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword, Source: "192.0.2.1"}); !errors.As(err, &th) {
		t.Fatalf("a new browser during the attack: %v", err)
	}
	again, err := s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword, Source: "192.0.2.1", Device: in.Device})
	if err != nil || again.Device == "" || again.Device == in.Device {
		t.Fatalf("the known browser during the attack: %+v %v", again, err)
	}
	if _, err := s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword, Device: in.Device}); !errors.As(err, &th) {
		t.Errorf("the replaced device cookie still exempts: %v", err)
	}
	// The browser's own failures count on its own key.
	for range freeAttempts {
		if _, err := s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: "wrong-password!", Device: again.Device}); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("a wrong password from the known browser: %v", err)
		}
	}
	if _, err := s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword, Device: again.Device}); !errors.As(err, &th) {
		t.Errorf("the known browser after its own failures: %v", err)
	}
	// An expired device cookie is no exemption.
	clk.Advance(DeviceLifetime + maxBlock)
	if err := s.PruneLoginFailures(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM login_devices`).Scan(&n); err != nil || n != 0 {
		t.Errorf("expired devices left: %d %v", n, err)
	}
}

// TestPasswordChangeForgetsDevices (review finding 5): after a password change, a device cookie
// copied earlier no longer has a throttle counter of its own, from any address; the browser that
// changed the password gets a new one. An administrator's reset does the same.
func TestPasswordChangeForgetsDevices(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	stolen, err := s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword, Source: "192.0.2.1"})
	if err != nil {
		t.Fatal(err)
	}
	changed, err := s.ChangePassword(ctx, stolen.Principal.User.ID, goodPassword, "another-good-password", "192.0.2.1", false)
	if err != nil || changed.Device == "" {
		t.Fatalf("change: %+v %v", changed, err)
	}
	keys, device, err := s.throttleKeys(ctx, Attempt{Username: DefaultAdminName, Device: stolen.Device, Source: "198.51.100.9"})
	if err != nil || device != nil || keys[0] != "user:"+DefaultAdminName {
		t.Errorf("the old device cookie still counts apart: %v %v", keys, err)
	}
	if _, device, _ := s.throttleKeys(ctx, Attempt{Username: DefaultAdminName, Device: changed.Device}); device == nil {
		t.Error("the browser that changed the password lost its device cookie")
	}
	u, _ := s.GetUser(ctx, stolen.Principal.User.ID)
	pw := "a-third-good-password"
	if _, err := s.UpdateUser(ctx, u.ID, u.Version, UserUpdate{Password: &pw}); err != nil {
		t.Fatal(err)
	}
	if _, device, _ := s.throttleKeys(ctx, Attempt{Username: DefaultAdminName, Device: changed.Device}); device != nil {
		t.Error("an administrator's reset left the device cookie counting apart")
	}
}

// TestSamePasswordTwiceIsNotAnAttempt (review finding 14): typing the current password as the new
// one is refused without counting, so a few slips never block the change.
func TestSamePasswordTwiceIsNotAnAttempt(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	in, err := s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword, Source: "192.0.2.1"})
	if err != nil {
		t.Fatal(err)
	}
	for range freeAttempts + 2 {
		if _, err := s.ChangePassword(ctx, in.Principal.User.ID, goodPassword, goodPassword, "192.0.2.1", false); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("same password: %v", err)
		}
	}
	if _, err := s.ChangePassword(ctx, in.Principal.User.ID, goodPassword, "another-good-password", "192.0.2.1", false); err != nil {
		t.Errorf("a real change after the slips: %v", err)
	}
}

// TestBlockAfterTheClockSteppedBack (#668): a block set while the clock was a day ahead lasts at
// most the longest block once the clock is set back, not a day more.
func TestBlockAfterTheClockSteppedBack(t *testing.T) {
	s, clk := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	for range freeAttempts {
		_, _, _ = s.Login(ctx, DefaultAdminName, "wrong-password!", "192.0.2.5")
	}
	back := clock.NewFake(clk.Now().Add(-24 * time.Hour))
	s.clock = back
	var th *ThrottledError
	if _, _, err := s.Login(ctx, DefaultAdminName, goodPassword, "192.0.2.5"); !errors.As(err, &th) || th.RetryAfter > maxBlock {
		t.Fatalf("a day back: %v", err)
	}
	back.Advance(maxBlock)
	if _, _, err := s.Login(ctx, DefaultAdminName, goodPassword, "192.0.2.5"); err != nil {
		t.Errorf("after the longest block: %v", err)
	}
}

// TestExpiredSessionsArePruned (#670): the daily pruning deletes the sessions past their idle or
// absolute limit, which no browser can use again; an active one stays.
func TestExpiredSessionsArePruned(t *testing.T) {
	s, clk := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	_, _, _ = s.Login(ctx, DefaultAdminName, goodPassword, "192.0.2.1")
	clk.Advance(DefaultSessionIdle + time.Second)
	active, _, err := s.Login(ctx, DefaultAdminName, goodPassword, "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PruneLoginFailures(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.Read().QueryRowContext(ctx, `SELECT count(*) FROM sessions`).Scan(&n); err != nil || n != 1 {
		t.Errorf("sessions left: %d %v", n, err)
	}
	if _, err := s.Session(ctx, active); err != nil {
		t.Errorf("the active session was pruned: %v", err)
	}
}
