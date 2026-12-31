// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/kfault"
)

// Specs 120 and 121: a kernel fault incident says what the kernel logged and where, on which kernel, and, when
// the machine restarted and the fault was logged again, that a restart does not clear it.
func TestKernelFaultSaysWhatTheLogSaid(t *testing.T) {
	r := renderer(t, "")
	r.Location = func() *time.Location { return time.UTC }
	s := incident.Snapshot{ID: 522, Root: "threshold:27/abc", RootName: "@linux_kernel_fault|pve2|warning", Severity: inventory.Medium,
		Reason: "@threshold|1.00||>|0|linux_kernel_fault", OpenedAt: opened}
	generic := map[string]string{
		"en":    "the kernel flagged a fault; the flag only goes away at the next boot, and only if the fault does not happen again",
		"pt-BR": "o kernel registrou uma falha; a marca só some no próximo boot, e só se a falha não se repetir",
	}
	cpa := kfault.Found{OK: true, Where: "arch/x86/mm/pat/set_memory.c:721", Func: "__change_page_attr_set_clr",
		Msg: "CPA detected W^X violation", Release: "7.0.14-32-pve"}
	back := opened.Add(16 * time.Hour)
	again := cpa
	again.Again = &back
	stamp := Stamp(back, time.UTC)
	for _, tc := range []struct {
		name   string
		found  kfault.Found
		en, pt string
	}{
		{"nothing read in the log", kfault.Found{}, generic["en"], generic["pt-BR"]},
		{"the fault of the boot", cpa,
			"the kernel logged CPA detected W^X violation (arch/x86/mm/pat/set_memory.c:721, __change_page_attr_set_clr), on kernel 7.0.14-32-pve; the flag only goes away at the next boot, and only if the fault does not happen again",
			"o kernel registrou CPA detected W^X violation (arch/x86/mm/pat/set_memory.c:721, __change_page_attr_set_clr), no kernel 7.0.14-32-pve; a marca só some no próximo boot, e só se a falha não se repetir"},
		{"only the place", kfault.Found{OK: true, Where: "mm/slub.c:4242"},
			"the kernel logged mm/slub.c:4242; the flag only goes away at the next boot, and only if the fault does not happen again",
			"o kernel registrou mm/slub.c:4242; a marca só some no próximo boot, e só se a falha não se repetir"},
		{"it came back after a restart", again,
			"the kernel logged CPA detected W^X violation (arch/x86/mm/pat/set_memory.c:721, __change_page_attr_set_clr), on kernel 7.0.14-32-pve; it came back after the restart of " + stamp + ": the fault happens at every boot, and a restart does not clear it",
			"o kernel registrou CPA detected W^X violation (arch/x86/mm/pat/set_memory.c:721, __change_page_attr_set_clr), no kernel 7.0.14-32-pve; ela voltou depois do reinício de " + stamp + ": a falha acontece em todo boot, e reiniciar não resolve"},
		{"it came back, the log unread", kfault.Found{Again: &back},
			"the kernel flagged a fault; it came back after the restart of " + stamp + ": the fault happens at every boot, and a restart does not clear it",
			"o kernel registrou uma falha; ela voltou depois do reinício de " + stamp + ": a falha acontece em todo boot, e reiniciar não resolve"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r.KernelFault = func(host, flag string, at, until time.Time) kfault.Found {
				if host != "pve2" || flag != "warning" || !at.Equal(opened) || !until.IsZero() {
					t.Errorf("asked for %s %s %s %s", host, flag, at, until)
				}
				return tc.found
			}
			if got := r.ReasonOf("en", s); got != tc.en {
				t.Errorf("en: %q\nwant %q", got, tc.en)
			}
			if got := r.ReasonOf("pt-BR", s); got != tc.pt {
				t.Errorf("pt-BR: %q\nwant %q", got, tc.pt)
			}
		})
	}
	// Another incident never asks.
	r.KernelFault = func(string, string, time.Time, time.Time) kfault.Found {
		t.Error("asked for an incident that is not a kernel fault")
		return kfault.Found{}
	}
	other := s
	other.RootName, other.Reason = "@linux_oom_kill|pve2", "@threshold|1.00||>|0|linux_oom_kill"
	r.ReasonOf("en", other)
}

// Spec 121: an incident closed because its fault was accepted says who accepted it, and until when
// Epiak stays quiet.
func TestClosingOfAnAcceptedKernelFault(t *testing.T) {
	r := renderer(t, "")
	end, res := opened.Add(time.Hour), incident.Accepted
	s := incident.Snapshot{ID: 522, Root: "threshold:27/abc", RootName: "@linux_kernel_fault|pve2|warning", Severity: inventory.Medium,
		Reason: "@threshold|1.00||>|0|linux_kernel_fault", OpenedAt: opened, ResolvedAt: &end, Resolution: &res, EndBy: "alex"}
	for lang, want := range map[string]string{
		"en":    "alex accepted this fault as known for the kernel it happens on. Epiak says nothing of it until the kernel logs another fault or another kernel is installed",
		"pt-BR": "alex aceitou esta falha como conhecida para o kernel em que ela acontece. O Epiak não fala mais dela até o kernel registrar outra falha ou outro kernel ser instalado",
	} {
		if what, closed := r.Closing(lang, s); what != want || closed == "" {
			t.Errorf("%s: %q, %q", lang, what, closed)
		}
	}
	s.EndBy = ""
	if what, _ := r.Closing("en", s); what != "This fault was accepted as known for the kernel it happens on. Epiak says nothing of it until the kernel logs another fault or another kernel is installed" {
		t.Errorf("without a name: %q", what)
	}
}
