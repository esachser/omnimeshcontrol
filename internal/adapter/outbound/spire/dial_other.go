// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package spire

import (
	"context"
	"fmt"
	"net"
)

// dialPipe always fails: named pipes exist only on Windows.
func dialPipe(_ context.Context, path string) (net.Conn, error) {
	return nil, fmt.Errorf("dial %q: %w", path, errNamedPipeUnsupported)
}
