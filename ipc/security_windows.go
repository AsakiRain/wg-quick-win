//go:build windows

package ipc

import (
	"context"
	"errors"
	"io"

	"github.com/Microsoft/go-winio"
)

// DefaultConnValidator returns the standard service-side IPC connection checks.
func DefaultConnValidator() ConnValidator {
	return ConnValidatorFunc(func(ctx context.Context, conn io.ReadWriteCloser) error {
		if _, ok := conn.(winio.PipeConn); !ok {
			return errors.New("ipc connection is not a Windows named pipe")
		}
		return nil
	})
}
