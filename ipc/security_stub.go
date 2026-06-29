//go:build !windows

package ipc

// DefaultConnValidator returns no validator outside Windows.
func DefaultConnValidator() ConnValidator {
	return nil
}
