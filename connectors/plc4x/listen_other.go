//go:build !linux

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
	"fmt"
	"net"
)

// listenTCP listens on addr. Binding to one interface (drone D-75) needs
// Linux; elsewhere a server that names one does not start.
func listenTCP(ctx context.Context, addr, iface string) (net.Listener, error) {
	if iface != "" {
		return nil, fmt.Errorf("answering on one interface (%s) needs Linux", iface)
	}
	var lc net.ListenConfig
	return lc.Listen(ctx, "tcp", addr)
}
