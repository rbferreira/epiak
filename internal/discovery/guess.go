// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"slices"
	"strings"
)

// Device types (shared with the network map). They are hints: GuessType makes them up from open
// ports, the vendor and the names, and a person can write over them.
const (
	TypeRouter      = "router"
	TypeSwitch      = "switch"
	TypeAccessPoint = "access-point"
	TypePrinter     = "printer"
	TypeCamera      = "camera"
	TypeNAS         = "nas"
	TypeServer      = "server"
	TypeWorkstation = "workstation"
	TypePhone       = "phone"
	TypeTV          = "tv"
	TypeIoT         = "iot"
	TypeUnknown     = "unknown"
)

// DeviceTypes lists the values of a device's type.
var DeviceTypes = []string{TypeRouter, TypeSwitch, TypeAccessPoint, TypePrinter, TypeCamera, TypeNAS, TypeServer,
	TypeWorkstation, TypePhone, TypeTV, TypeIoT, TypeUnknown}

// Coarse operating systems of the guess. "linux" stands for Linux or another Unix-like system with
// an SSH service; "embedded" for the firmware of network gear, printers, cameras and the like.
const (
	OSWindows  = "windows"
	OSLinux    = "linux"
	OSMacOS    = "macos"
	OSEmbedded = "embedded"
)

// ValidType says whether s is a device type.
func ValidType(s string) bool { return slices.Contains(DeviceTypes, s) }

// nameTokens map a word of a device's name to a type ("lab-switch-2" is a switch).
var nameTokens = map[string]string{
	"router": TypeRouter, "gateway": TypeRouter, "gw": TypeRouter,
	"switch": TypeSwitch, "sw": TypeSwitch,
	"ap": TypeAccessPoint, "wifi": TypeAccessPoint, "wlan": TypeAccessPoint,
	"printer": TypePrinter, "cam": TypeCamera, "camera": TypeCamera, "ipcam": TypeCamera,
	"nas": TypeNAS, "tv": TypeTV, "iphone": TypePhone, "android": TypePhone,
	// Ubiquiti's product prefixes (spec 077): its gear is often named after the model.
	"uap": TypeAccessPoint, "u6": TypeAccessPoint, "u7": TypeAccessPoint,
	"usw": TypeSwitch,
	"udm": TypeRouter, "ucg": TypeRouter, "uxg": TypeRouter, "usg": TypeRouter,
}

// vendorTypes map words of a vendor to the one kind of device that vendor mostly makes.
var vendorTypes = []struct {
	typ   string
	words []string
}{
	{TypePrinter, []string{"brother", "canon", "epson", "lexmark", "xerox", "kyocera", "ricoh", "konica", "zebra"}},
	{TypeCamera, []string{"hikvision", "dahua", "reolink", "amcrest", "axis communications", "foscam", "wyze", "arlo"}},
	{TypeNAS, []string{"synology", "qnap", "asustor", "terramaster", "drobo"}},
	{TypeAccessPoint, []string{"ruckus", "cambium", "engenius", "aruba"}},
	{TypeRouter, []string{"mikrotik", "routerboard", "fortinet", "sonicwall", "palo alto", "peplink"}},
	{TypeTV, []string{"roku", "vizio", "hisense", "tcl", "lg electronics"}},
	{TypeIoT, []string{"espressif", "tuya", "allterco", "itead", "sonoff", "amazon technologies", "ecobee", "nest labs", "signify", "philips lighting", "sonos"}},
	{TypePhone, []string{"oneplus", "xiaomi", "oppo", "vivo mobile", "huawei device", "motorola mobility"}},
}

// networkVendors make many kinds of network gear; with only management ports open the device is
// taken for a switch, and for a router if it also runs DNS.
var networkVendors = []string{"ubiquiti", "tp-link", "netgear", "d-link", "zyxel", "cisco", "huawei technologies", "juniper"}

// managementPorts are the ports network gear answers on.
var managementPorts = []int{22, 23, 53, 80, 443, 8080, 8443, 9443}

func hasAny(have []int, want ...int) bool {
	for _, p := range want {
		if slices.Contains(have, p) {
			return true
		}
	}
	return false
}

func vendorHas(vendor string, words []string) bool {
	for _, w := range words {
		if strings.Contains(vendor, w) {
			return true
		}
	}
	return false
}

// GuessType makes a device's type and coarse operating system up from its open ports, its vendor
// and its names. It is a hint, never a fact: the screen says so, and a person's edit wins. The
// operating system is "" when nothing points to one. There is no TTL in it: ADR-0018 mentions the
// ICMP TTL, but the unprivileged echo the scan sends does not return it.
func GuessType(ports []int, vendor string, names []string) (typ, osName string) {
	v := strings.ToLower(vendor)
	typ = guessType(ports, v, names)
	osName = guessOS(ports, v, typ)
	return typ, osName
}

func guessType(ports []int, v string, names []string) string {
	for _, n := range names {
		for _, tok := range strings.FieldsFunc(strings.ToLower(n), func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') }) {
			if t, ok := nameTokens[tok]; ok {
				return t
			}
		}
	}
	for _, vt := range vendorTypes {
		if vendorHas(v, vt.words) {
			return vt.typ
		}
	}
	apple := strings.Contains(v, "apple")
	switch {
	case apple && hasAny(ports, 22, 5900, 445, 548):
		return TypeWorkstation
	case apple && len(ports) == 0:
		return TypePhone
	case strings.Contains(v, "samsung") && len(ports) == 0:
		return TypePhone
	case vendorHas(v, networkVendors) && len(ports) > 0 && !slices.ContainsFunc(ports, func(p int) bool { return !slices.Contains(managementPorts, p) }):
		if slices.Contains(ports, 53) {
			return TypeRouter
		}
		return TypeSwitch
	case hasAny(ports, 631, 515) || (slices.Contains(ports, 9100) && !slices.Contains(ports, 22)):
		return TypePrinter
	case slices.Contains(ports, 554):
		return TypeCamera
	case hasAny(ports, 3389, 9182):
		return TypeWorkstation
	case hasAny(ports, 8006, 6443, 3306, 5432, 9090, 1883, 8123, 2375, 9200):
		return TypeServer
	case slices.Contains(ports, 22):
		return TypeServer
	case hasAny(ports, 445, 139):
		return TypeWorkstation
	}
	return TypeUnknown
}

// embeddedTypes run firmware, whoever made them: an Apple access point is not a Mac (spec 077).
var embeddedTypes = []string{TypeRouter, TypeSwitch, TypeAccessPoint, TypePrinter, TypeCamera, TypeTV, TypeIoT}

func guessOS(ports []int, v, typ string) string {
	switch {
	case slices.Contains(embeddedTypes, typ):
		return OSEmbedded
	case hasAny(ports, 3389, 9182) || (hasAny(ports, 445, 139, 135) && !slices.Contains(ports, 22) && typ == TypeWorkstation):
		return OSWindows
	case strings.Contains(v, "apple") && hasAny(ports, 22, 5900, 445, 548):
		return OSMacOS
	case typ == TypeNAS || hasAny(ports, 22, 8006, 6443, 9100):
		return OSLinux
	}
	return ""
}

// GatewayLike says a device that answers DNS at the first address of its range, with nothing open
// but management ports, is the range's router (spec 077): the convention of nearly every network,
// and the guess a server or "unknown" gives way to. A DNS server elsewhere in the range (a Pi-hole)
// stays a server, and so does a server at the first address that runs more than DNS and a console.
func GatewayLike(address, cidr string, ports []int) bool {
	if !slices.Contains(ports, 53) || slices.ContainsFunc(ports, func(p int) bool { return !slices.Contains(managementPorts, p) }) {
		return false
	}
	p, err := ParseCIDR(cidr)
	if err != nil || !p.Addr().Is4() {
		return false
	}
	first := p.Masked().Addr().Next()
	return first.String() == address
}
