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
	"errors"
	"net"
	"syscall"
	"unsafe"
)

// ifaceIPv4 is the IPv4 address of the interface name, nil when it has
// none, errNoInterface when there is no such interface. It asks with
// SIOCGIFADDR on an IPv4 socket, not netlink: comm runs with
// RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_PACKET, where Go's
// net.Interfaces and net.InterfaceByName fail (drone unit, 2026-12-10).
func ifaceIPv4(name string) (net.IP, error) {
	if !validInterface(name) {
		return nil, errNoInterface
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(fd)
	var req [40]byte // struct ifreq: the name, then a struct sockaddr_in
	copy(req[:16], name)
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.SIOCGIFADDR, uintptr(unsafe.Pointer(&req[0])))
	switch {
	case errno == 0:
		return net.IPv4(req[20], req[21], req[22], req[23]), nil
	case errors.Is(errno, syscall.ENODEV):
		return nil, errNoInterface
	case errors.Is(errno, syscall.EADDRNOTAVAIL):
		return nil, nil // up or down, but no IPv4 address
	}
	return nil, errno
}
