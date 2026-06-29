//go:build !windows

package daemon

import "errors"

// RunServiceFromConfig is only available on Windows.
func RunServiceFromConfig(configPath string) error {
	return RunServiceFromConfigWithOptions(configPath, RuntimeOptions{})
}

// RunServiceFromConfigWithOptions is only available on Windows.
func RunServiceFromConfigWithOptions(configPath string, opts RuntimeOptions) error {
	return errors.New("Windows service mode is only supported on Windows")
}

// RunConsoleFromConfig is only available on Windows.
func RunConsoleFromConfig(configPath string) error {
	return errors.New("daemon console mode is only supported on Windows")
}
