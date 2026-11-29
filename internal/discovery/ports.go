// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"slices"
	"sort"
)

// Port lists (ADR-0018). The short list is about 25 ports, each of which suggests a check or a
// package; the long list is the 100 most common TCP service ports. Both are Epiak's own, written
// from common service assignments, not copied from another scanner.
var (
	shortPorts = []int{21, 22, 23, 25, 53, 80, 139, 443, 445, 554, 631, 1883, 3306, 3389, 5432, 5900, 6443,
		8006, 8080, 8123, 8443, 9090, 9100, 9182, 9443}
	moreLongPorts = []int{7, 20, 37, 43, 79, 81, 88, 110, 111, 119, 135, 143, 179, 389, 427, 464, 465, 514, 515,
		548, 587, 636, 873, 902, 993, 995, 1080, 1194, 1433, 1521, 1720, 1723, 2049, 2181, 2375, 2376, 2379,
		3000, 3128, 3260, 3632, 4369, 4443, 5000, 5060, 5222, 5357, 5671, 5672, 5984, 6379, 7001, 7443, 8000,
		8008, 8081, 8086, 8088, 8181, 8200, 8300, 8500, 8883, 8888, 9000, 9042, 9092, 9200, 9300, 10000,
		10050, 11211, 15672, 27017, 50000}
)

// The port lists a setting chooses between.
const (
	ListShort = "short"
	ListLong  = "long"
)

// MaxExtraPorts bounds what an administrator adds to the list.
const MaxExtraPorts = 100

// ShortPorts and LongPorts return copies of the two lists.
func ShortPorts() []int { return slices.Clone(shortPorts) }

// LongPorts returns the 100 ports of the long list, sorted.
func LongPorts() []int {
	out := append(slices.Clone(shortPorts), moreLongPorts...)
	sort.Ints(out)
	return out
}

// PortList is what a scan connects to: the chosen list plus the extra ports, each once, sorted.
func PortList(list string, extra []int) []int {
	base := shortPorts
	if list == ListLong {
		base = LongPorts()
	}
	out := slices.Clone(base)
	for _, p := range extra {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	sort.Ints(out)
	return out
}

// SuggestedCheck is a check the open ports of a device suggest.
type SuggestedCheck struct {
	Name string `json:"name"`
	Type string `json:"type"` // tcp or tls
	Port int    `json:"port"`
}

// Suggestion is what the open ports of a device suggest (#123): checks to create with the host and
// packages to consider.
type Suggestion struct {
	Checks   []SuggestedCheck `json:"checks"`
	Packages []string         `json:"packages"`
}

// service names the check a short-list port suggests.
var service = map[int]string{
	21: "ftp", 22: "ssh", 23: "telnet", 25: "smtp", 53: "dns", 80: "http", 139: "netbios", 443: "https",
	445: "smb", 554: "rtsp", 631: "ipp", 1883: "mqtt", 3306: "mysql", 3389: "rdp", 5432: "postgres", 5900: "vnc",
	6443: "kube-api", 8006: "proxmox", 8080: "http-alt", 8123: "home-assistant", 8443: "https-alt",
	9090: "prometheus", 9100: "node-exporter", 9182: "windows-exporter", 9443: "https-9443",
}

// Suggest turns open ports into suggested checks: a TCP check for each port of the short list, and a
// certificate-expiry check beside the one for 443. The packages follow the guess, not a port alone
// (spec 077): Linux for a Linux guess, Windows for a Windows one, Proxmox for its API, so a Mac or a
// switch with SSH open is never offered the Linux package.
func Suggest(open []int, typ, osName string) Suggestion {
	s := Suggestion{Checks: []SuggestedCheck{}, Packages: []string{}}
	ports := slices.Clone(open)
	sort.Ints(ports)
	for _, p := range ports {
		name, ok := service[p]
		if !ok {
			continue
		}
		s.Checks = append(s.Checks, SuggestedCheck{Name: name, Type: "tcp", Port: p})
		if p == 443 {
			s.Checks = append(s.Checks, SuggestedCheck{Name: "certificate", Type: "tls", Port: p})
		}
	}
	switch osName {
	case OSLinux:
		if typ == TypeServer || typ == TypeNAS || typ == TypeUnknown {
			s.Packages = append(s.Packages, "linux")
		}
	case OSWindows:
		s.Packages = append(s.Packages, "windows")
	}
	if slices.Contains(ports, 8006) {
		s.Packages = append(s.Packages, "proxmox")
	}
	return s
}

// clearText are the remote-access services that send passwords in the clear (spec 077). TFTP is UDP
// and never scanned.
var clearText = map[int]string{21: "ftp", 23: "telnet", 2323: "telnet", 512: "rexec", 513: "rlogin", 514: "rsh"}

// Exposed names the services of a device worth a look: a clear-text remote access, and file sharing
// (SMB) on a device that is not a workstation or a NAS, where nobody expects it. Each name once, in
// port order; empty, never nil.
func Exposed(open []int, typ string) []string {
	out := []string{}
	ports := slices.Clone(open)
	sort.Ints(ports)
	add := func(n string) {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	for _, p := range ports {
		if n, ok := clearText[p]; ok {
			add(n)
		}
		if (p == 139 || p == 445) && typ != TypeWorkstation && typ != TypeNAS {
			add("smb")
		}
	}
	return out
}
