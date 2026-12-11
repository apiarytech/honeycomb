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
	"net"
	"os"
	"runtime"
	"strings"
	"testing"
)

// TestClientInterface: interface= leaves the URL PLC4X gets (drone D-75).
func TestClientInterface(t *testing.T) {
	for raw, want := range map[string][2]string{
		"modbus-tcp://10.0.0.5:502?default-unit-identifier=1&interface=eth1": {"modbus-tcp://10.0.0.5:502?default-unit-identifier=1", "eth1"},
		"modbus-tcp://10.0.0.5:502?interface=eth0":                           {"modbus-tcp://10.0.0.5:502", "eth0"},
		"opcua:tcp://h:4840/p?interface=eth1&security-policy=None":           {"opcua:tcp://h:4840/p?security-policy=None", "eth1"},
		"s7://10.0.0.9": {"s7://10.0.0.9", ""},
		"modbus-rtu:serial:///dev/ttyAMA2?serial.baud-rate=9600": {"modbus-rtu:serial:///dev/ttyAMA2?serial.baud-rate=9600", ""},
	} {
		u, i := clientInterface(raw)
		if u != want[0] || i != want[1] {
			t.Errorf("%s: %q %q", raw, u, i)
		}
	}
}

// TestCheckClientLAN: a device is reached on the interface chosen for it,
// or the connection is refused with the reason.
func TestCheckClientLAN(t *testing.T) {
	lo := loName(t)
	if err := checkClientLAN("modbus-tcp://127.0.0.1:502", lo); err != nil {
		t.Fatal(err)
	}
	err := checkClientLAN("modbus-tcp://127.0.0.1:502", "nope9")
	if err == nil || !strings.Contains(err.Error(), "no interface nope9") {
		t.Fatalf("wrong LAN passed: %v", err)
	}
	if err := checkClientLAN("modbus-rtu:serial:///dev/ttyAMA2", "eth1"); err != nil {
		t.Fatalf("a serial port has no LAN: %v", err)
	}
	if err := checkClientLAN("modbus-tcp://127.0.0.1:502", ""); err != nil {
		t.Fatal(err)
	}
}

// TestWritesFromReadOnly: a master that reached the server on a read-only
// interface reads only; one elsewhere writes; one that cannot be placed
// reads only.
func TestWritesFromReadOnly(t *testing.T) {
	lo := loName(t)
	at := func(ip string, zone string) net.Addr { return &net.TCPAddr{IP: net.ParseIP(ip), Port: 502, Zone: zone} }
	cases := []struct {
		readOnly []string
		local    net.Addr
		want     bool
	}{
		{nil, at("127.0.0.1", ""), true},
		{[]string{lo}, at("127.0.0.1", ""), false},
		{[]string{"nope9"}, at("127.0.0.1", ""), true},
		{[]string{"eth1"}, at("fe80::1", "eth1"), false},
		{[]string{"eth1"}, at("fe80::1", "eth0"), true},
		{[]string{"eth1"}, at("2001:db8::1", ""), false},
	}
	for _, c := range cases {
		if got := writesFromReadOnly(c.readOnly, c.local); got != c.want {
			t.Errorf("%v from %v: writes %v", c.readOnly, c.local, got)
		}
	}
}

// loName is the loopback interface: "lo" on Linux, where it need not be
// looked up (under comm's sandbox net.Interfaces fails), else looked up.
func loName(t *testing.T) string {
	if runtime.GOOS == "linux" {
		return "lo"
	}
	return loopbackName(t)
}

// TestCheckClientLANEnv checks a real device on a real LAN when
// PLC4X_LAN_CHECK is "url,interface" or "url,interface,fail" (bench only).
func TestCheckClientLANEnv(t *testing.T) {
	v := os.Getenv("PLC4X_LAN_CHECK")
	if v == "" {
		t.Skip("PLC4X_LAN_CHECK not set")
	}
	f := strings.Split(v, ",")
	err := checkClientLAN(f[0], f[1])
	t.Logf("%s on %s: %v", f[0], f[1], err)
	if fail := len(f) > 2; (err != nil) != fail {
		t.Fatalf("want refused %v, got %v", fail, err)
	}
}
