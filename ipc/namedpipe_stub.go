//go:build !windows

package ipc

import (
	"context"
	"errors"
	"io"
	"net"
)

const (
	DefaultPipePath                   = `\\.\pipe\wg-quick-win`
	DefaultPipeSecurityDescriptor     = "D:(A;;GA;;;SY)(A;;GA;;;BA)"
	InteractivePipeSecurityDescriptor = "D:(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;IU)S:(ML;;NW;;;ME)"
)

// ListenNamedPipe is only available on Windows.
func ListenNamedPipe(path string) (net.Listener, error) {
	return ListenNamedPipeWithOptions(path, false)
}

// ListenNamedPipeWithOptions is only available on Windows.
func ListenNamedPipeWithOptions(path string, allowInteractiveUsers bool) (net.Listener, error) {
	return nil, errors.New("named pipes are only supported on Windows")
}

// NamedPipeDialer is only available on Windows.
func NamedPipeDialer(path string) Dialer {
	return func(ctx context.Context) (io.ReadWriteCloser, error) {
		return nil, errors.New("named pipes are only supported on Windows")
	}
}
