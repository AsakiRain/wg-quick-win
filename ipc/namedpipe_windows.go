//go:build windows

package ipc

import (
	"context"
	"io"
	"net"

	"github.com/Microsoft/go-winio"
)

const (
	// DefaultPipePath is the service IPC named pipe path.
	DefaultPipePath = `\\.\pipe\wg-quick-win`

	// DefaultPipeSecurityDescriptor allows LocalSystem and Administrators.
	DefaultPipeSecurityDescriptor = "D:(A;;GA;;;SY)(A;;GA;;;BA)"
)

// ListenNamedPipe creates a Windows named pipe listener for the IPC server.
func ListenNamedPipe(path string) (net.Listener, error) {
	if path == "" {
		path = DefaultPipePath
	}
	return winio.ListenPipe(path, &winio.PipeConfig{
		SecurityDescriptor: DefaultPipeSecurityDescriptor,
		MessageMode:        false,
		InputBufferSize:    MaxPayloadSize + headerSize,
		OutputBufferSize:   MaxPayloadSize + headerSize,
	})
}

// NamedPipeDialer returns a client dialer for a Windows named pipe.
func NamedPipeDialer(path string) Dialer {
	if path == "" {
		path = DefaultPipePath
	}
	return func(ctx context.Context) (io.ReadWriteCloser, error) {
		return winio.DialPipeContext(ctx, path)
	}
}
