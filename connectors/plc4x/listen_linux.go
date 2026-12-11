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
	"syscall"
)

// listenTCP listens on addr; with iface, only on that network interface
// (SO_BINDTODEVICE, drone D-75). Since Linux 5.7 a process needs no
// capability to bind a socket that is not bound yet. Two listeners on the
// same port, each bound to its own interface, do not conflict.
func listenTCP(ctx context.Context, addr, iface string) (net.Listener, error) {
	lc := net.ListenConfig{}
	if iface != "" {
		lc.Control = func(_, _ string, rc syscall.RawConn) error {
			var serr error
			if err := rc.Control(func(fd uintptr) {
				serr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, iface)
			}); err != nil {
				return err
			}
			return serr
		}
	}
	return lc.Listen(ctx, "tcp", addr)
}
