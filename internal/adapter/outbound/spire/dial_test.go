// SPDX-License-Identifier: GPL-3.0-or-later

package spire

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	entryv1 "github.com/spiffe/spire-api-sdk/proto/spire/api/server/entry/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestServerTarget(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		wantTarget string
		wantDialer bool
	}{
		{"plain TCP", "127.0.0.1:8081", "127.0.0.1:8081", false},
		{"TCP with scheme", "tcp://spire:8081", "spire:8081", false},
		{"unix socket", "unix:///run/spire/api.sock", "passthrough:////run/spire/api.sock", true},
		{"full pipe path", `\\.\pipe\spire-server\private\api`, `passthrough:///\\.\pipe\spire-server\private\api`, true},
		{"pipe with scheme", `npipe://\\.\pipe\custom`, `passthrough:///\\.\pipe\custom`, true},
		{"short server pipe", `\\spire-server\private\api`, `passthrough:///\\.\pipe\spire-server\private\api`, true},
		{"short agent pipe", `\\spire-agent\public\api`, `passthrough:///\\.\pipe\spire-agent\public\api`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target, dialer := serverTarget(tt.raw)
			if target != tt.wantTarget {
				t.Errorf("target = %q, want %q", target, tt.wantTarget)
			}
			if (dialer != nil) != tt.wantDialer {
				t.Errorf("dialer set = %v, want %v", dialer != nil, tt.wantDialer)
			}
		})
	}
}

// TestDialSpire_UnixSocket proves that a call reaches a server on a Unix
// socket, the usual setup on Linux.
func TestDialSpire_UnixSocket(t *testing.T) {
	// t.TempDir can exceed the 108-byte limit for socket paths.
	dir, err := os.MkdirTemp("", "omm")
	if err != nil {
		t.Fatalf("create temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.ToSlash(filepath.Join(dir, "s.sock"))

	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Skipf("unix sockets unavailable: %v", err)
	}
	server := grpc.NewServer()
	entryv1.RegisterEntryServer(server, entryv1.UnimplementedEntryServer{})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := dialSpire(ctx, Config{ServerAddr: "unix://" + path})
	if err != nil {
		t.Fatalf("dialSpire() error = %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	// The server implements no method, so Unimplemented means the call arrived.
	_, err = entryv1.NewEntryClient(conn).CountEntries(ctx, &entryv1.CountEntriesRequest{})
	if status.Code(err) != codes.Unimplemented {
		t.Fatalf("CountEntries() error = %v, want code %v", err, codes.Unimplemented)
	}
}

func TestDialPipe_UnsupportedOutsideWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("named pipes are supported on Windows")
	}
	if _, err := dialPipe(context.Background(), `\\.\pipe\x`); !errors.Is(err, errNamedPipeUnsupported) {
		t.Fatalf("dialPipe() error = %v, want %v", err, errNamedPipeUnsupported)
	}
}
