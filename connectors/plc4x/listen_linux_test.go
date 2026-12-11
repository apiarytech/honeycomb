//go:build linux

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
	"context"
	"net"
	"strconv"
	"testing"
)

// otherInterface is an interface up with an IPv4 address other than lo, or
// "" when the machine has none.
func otherInterface(t *testing.T) (string, net.IP) {
	t.Helper()
	ifs, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 || i.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				return i.Name, n.IP
			}
		}
	}
	return "", nil
}

// TestListenOnInterface: two servers share a port, each on its own
// interface (drone D-75); a client reaches the one on its interface only.
func TestListenOnInterface(t *testing.T) {
	ctx := context.Background()
	other, ip := otherInterface(t)
	if other == "" {
		t.Skip("no interface but lo")
	}
	a, err := listenOn(ctx, "0.0.0.0:0", "lo")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	port := strconv.Itoa(a.Addr().(*net.TCPAddr).Port)
	b, err := listenOn(ctx, "0.0.0.0:"+port, other)
	if err != nil {
		t.Fatalf("second server on %s, same port: %v", other, err)
	}
	defer b.Close()
	if _, err := listenOn(ctx, "0.0.0.0:"+port, ""); err == nil {
		t.Fatal("a server on every interface took a port two bound servers hold")
	}
	accepted := func(ln net.Listener) chan net.Addr {
		ch := make(chan net.Addr, 1)
		go func() {
			c, err := ln.Accept()
			if err == nil {
				ch <- c.LocalAddr()
				c.Close()
			}
		}()
		return ch
	}
	onA, onB := accepted(a), accepted(b)
	for _, to := range []string{"127.0.0.1", ip.String()} {
		c, err := net.Dial("tcp", net.JoinHostPort(to, port))
		if err != nil {
			t.Fatalf("dial %s: %v", to, err)
		}
		c.Close()
	}
	if got := (<-onA).(*net.TCPAddr).IP.String(); got != "127.0.0.1" {
		t.Errorf("lo server took a client at %s", got)
	}
	if got := (<-onB).(*net.TCPAddr).IP.String(); got != ip.String() {
		t.Errorf("%s server took a client at %s", other, got)
	}
}

// TestListenInterfaceParam reads interface= and refuses a bad name.
func TestListenInterfaceParam(t *testing.T) {
	for raw, want := range map[string]string{"": "", "eth1": "eth1", " eth0 ": "eth0"} {
		got, err := listenInterface(map[string][]string{"interface": {raw}})
		if err != nil || got != want {
			t.Errorf("%q: %q, %v", raw, got, err)
		}
	}
	for _, bad := range []string{"eth0/1", "a:b", "sixteen-chars-xx", ".."} {
		if _, err := listenInterface(map[string][]string{"interface": {bad}}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
