/*
 * Copyright (C) 2026 Franklin D. Amador
 *
 * This software is dual-licensed under the terms of the GPL v3.0 and
 * a commercial license. You may choose to use this software under either
 * license.
 *
 * See the LICENSE files in the project root for full license text.
 */

package plc4x

import (
	"fmt"
	"net"
	"regexp"
	"strings"
)

// A client connection's URL may name the LAN its device is on, as the
// interface the unit reaches it by (drone D-75):
//
//	modbus-tcp://10.10.0.30:502?default-unit-identifier=1&interface=eth1
//
// The kernel still picks the way out by the device's address; the connector
// only checks, before it connects, that the way out is that interface, and
// refuses the connection otherwise, so a device typed with another LAN's
// address shows why it is not reached. The option never reaches PLC4X.

// clientInterface splits a client URL into the URL PLC4X gets (without
// interface=) and the interface named, "" for none.
func clientInterface(raw string) (string, string) {
	head, query, ok := strings.Cut(raw, "?")
	if !ok {
		return raw, ""
	}
	var keep []string
	iface := ""
	for _, kv := range strings.Split(query, "&") {
		if k, v, _ := strings.Cut(kv, "="); k == "interface" {
			iface = strings.TrimSpace(v)
			continue
		}
		if kv != "" {
			keep = append(keep, kv)
		}
	}
	if len(keep) == 0 {
		return head, iface
	}
	return head + "?" + strings.Join(keep, "&"), iface
}

// urlHost is the host of a client URL ("modbus-tcp://10.1.2.3:502",
// "opcua:tcp://[fe80::1]:4840/path"), "" when it has none.
var urlHost = regexp.MustCompile(`^[^/]*://(\[[^\]]+\]|[^/:?\[\]]+)`)

// checkClientLAN says why the device of a client URL is not reached on
// iface, or nil: the interface whose address the kernel would send from to
// the device's address must be iface. A URL without a host (a serial port)
// passes.
func checkClientLAN(raw, iface string) error {
	if iface == "" {
		return nil
	}
	m := urlHost.FindStringSubmatch(raw)
	if m == nil {
		return nil
	}
	host := strings.Trim(m[1], "[]")
	c, err := net.Dial("udp", net.JoinHostPort(host, "9")) // no packet is sent
	if err != nil {
		return fmt.Errorf("no way to %s: %w", host, err)
	}
	local := c.LocalAddr().(*net.UDPAddr).IP
	_ = c.Close()
	via, err := interfaceOf(local)
	if err != nil {
		return err
	}
	if via != iface {
		return fmt.Errorf("%s is reached on %s, not on %s, the LAN chosen for the device: check its address", host, via, iface)
	}
	return nil
}

// interfaceOf names the interface that has ip.
func interfaceOf(ip net.IP) (string, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return "", err
	}
	for _, i := range ifs {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
				return i.Name, nil
			}
		}
	}
	return "", fmt.Errorf("no interface has %s", ip)
}
