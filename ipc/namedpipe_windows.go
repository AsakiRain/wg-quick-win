//go:build windows

package ipc

import (
	"context"
	"io"
	"net"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const (
	// DefaultPipePath is the service IPC named pipe path.
	DefaultPipePath = `\\.\pipe\wg-quick-win`

	// DefaultPipeSecurityDescriptor allows LocalSystem and Administrators.
	DefaultPipeSecurityDescriptor     = "D:(A;;GA;;;SY)(A;;GA;;;BA)S:(ML;;NW;;;ME)"
	InteractivePipeSecurityDescriptor = "D:(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;IU)S:(ML;;NW;;;ME)"
)

// ListenNamedPipe creates a Windows named pipe listener for the IPC server.
func ListenNamedPipe(path string) (net.Listener, error) {
	return ListenNamedPipeWithOptions(path, false)
}

// ListenNamedPipeWithOptions creates a Windows named pipe listener for the IPC server.
func ListenNamedPipeWithOptions(path string, allowInteractiveUsers bool) (net.Listener, error) {
	if path == "" {
		path = DefaultPipePath
	}
	sddl := DefaultPipeSecurityDescriptor
	if allowInteractiveUsers {
		sddl = InteractivePipeSecurityDescriptor
	}
	return winio.ListenPipe(path, &winio.PipeConfig{
		SecurityDescriptor: sddl,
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
		return winio.DialPipeAccessImpLevel(
			ctx,
			path,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			winio.PipeImpLevelIdentification,
		)
	}
}
