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
	lo, err := interfaceOf(net.IPv4(127, 0, 0, 1))
	if err != nil {
		t.Skip(err)
	}
	if err := checkClientLAN("modbus-tcp://127.0.0.1:502", lo); err != nil {
		t.Fatal(err)
	}
	err = checkClientLAN("modbus-tcp://127.0.0.1:502", "nope9")
	if err == nil || !strings.Contains(err.Error(), "not on nope9") {
		t.Fatalf("wrong LAN passed: %v", err)
	}
	if err := checkClientLAN("modbus-rtu:serial:///dev/ttyAMA2", "eth1"); err != nil {
		t.Fatalf("a serial port has no LAN: %v", err)
	}
	if err := checkClientLAN("modbus-tcp://127.0.0.1:502", ""); err != nil {
		t.Fatal(err)
	}
}
