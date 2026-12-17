// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package spire

import (
	"context"
	"net"

	"github.com/Microsoft/go-winio"
)

// dialPipe connects to a Windows named pipe, such as \\.\pipe\spire-server\private\api.
func dialPipe(ctx context.Context, path string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, path)
}
