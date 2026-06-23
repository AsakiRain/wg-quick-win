//go:build !windows

package ipc

import (
	"context"
	"errors"
	"io"
	"net"
)

const (
	DefaultPipePath               = `\\.\pipe\wg-quick-win`
	DefaultPipeSecurityDescriptor = "D:(A;;GA;;;SY)(A;;GA;;;BA)"
)

// ListenNamedPipe is only available on Windows.
func ListenNamedPipe(path string) (net.Listener, error) {
	return nil, errors.New("named pipes are only supported on Windows")
}

// NamedPipeDialer is only available on Windows.
func NamedPipeDialer(path string) Dialer {
	return func(ctx context.Context) (io.ReadWriteCloser, error) {
		return nil, errors.New("named pipes are only supported on Windows")
	}
}
