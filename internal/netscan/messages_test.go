// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package netscan

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/rbferreira/epiak/internal/clock"
)

func TestMDNSAndNetBIOSMessages(t *testing.T) {
	ip := netip.MustParseAddr("192.0.2.7")
	if reverseName(ip) != "7.2.0.192.in-addr.arpa." {
		t.Errorf("reverse name %s", reverseName(ip))
	}
	q, err := mdnsQuery(ip, 7)
	if err != nil {
		t.Fatal(err)
	}
	var p dnsmessage.Parser
	h, err := p.Start(q)
	qs, _ := p.AllQuestions()
	if err != nil || h.ID != 7 || len(qs) != 1 || qs[0].Type != dnsmessage.TypePTR || qs[0].Name.String() != "7.2.0.192.in-addr.arpa." {
		t.Fatalf("query %+v %+v %v", h, qs, err)
	}

	// An answer with a PTR and something else.
	ans := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: 7, Response: true, Authoritative: true})
	_ = ans.StartQuestions()
	_ = ans.Question(qs[0])
	_ = ans.StartAnswers()
	_ = ans.AResource(dnsmessage.ResourceHeader{Name: qs[0].Name, Class: dnsmessage.ClassINET}, dnsmessage.AResource{A: [4]byte{192, 0, 2, 7}})
	_ = ans.PTRResource(dnsmessage.ResourceHeader{Name: qs[0].Name, Class: dnsmessage.ClassINET}, dnsmessage.PTRResource{PTR: dnsmessage.MustNewName("printer.local.")})
	msg, err := ans.Finish()
	if err != nil {
		t.Fatal(err)
	}
	if got := parseMDNS(msg, 7); !slices.Equal(got, []string{"printer.local"}) {
		t.Errorf("answer: %v", got)
	}
	if parseMDNS(msg, 8) != nil || parseMDNS(q, 7) != nil || parseMDNS([]byte{1, 2}, 7) != nil {
		t.Error("something that is not the answer was taken for one")
	}

	// NetBIOS: the request, and an answer with a workstation name, a group name and a service.
	req := nbstatQuery(9)
	if len(req) != 50 || req[12] != 0x20 || !bytes.HasSuffix(req, []byte{0, 0, 0x21, 0, 1}) {
		t.Errorf("request % x", req)
	}
	entry := func(name string, suffix byte, flags uint16) []byte {
		b := []byte(name + strings.Repeat(" ", 15-len(name)))
		b = append(b, suffix)
		return binary.BigEndian.AppendUint16(b, flags)
	}
	resp := []byte{0, 9, 0x84, 0, 0, 0, 0, 1, 0, 0, 0, 0}
	resp = append(resp, 0xC0, 0x0C, 0, 0x21, 0, 1, 0, 0, 0, 0, 0, 0)
	resp = append(resp, 3)
	resp = append(resp, entry("DESK-PC", 0x00, 0x0400)...)
	resp = append(resp, entry("WORKGROUP", 0x00, 0x8400)...) // a group
	resp = append(resp, entry("DESK-PC", 0x20, 0x0400)...)   // the file server service
	if got := parseNBSTAT(resp, 9); !slices.Equal(got, []string{"DESK-PC"}) {
		t.Errorf("node status: %v", got)
	}
	if parseNBSTAT(resp, 10) != nil || parseNBSTAT(resp[:20], 9) != nil || parseNBSTAT(nil, 9) != nil {
		t.Error("a bad answer gave names")
	}
}

func TestPacerSlots(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC))
	p := newPacer(clk, 50)
	for i := range 10 {
		if got, want := p.reserve(), time.Duration(i)*20*time.Millisecond; got != want {
			t.Errorf("slot %d waits %s, want %s", i, got, want)
		}
	}
	clk.Advance(time.Hour) // an idle pacer saves up nothing
	if got := p.reserve(); got != 0 {
		t.Errorf("after a pause: %s", got)
	}
	if got := p.reserve(); got != 20*time.Millisecond {
		t.Errorf("then: %s", got)
	}
}
