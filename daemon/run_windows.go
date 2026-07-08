//go:build windows

package daemon

import "fmt"

var runWindowsService = RunWindowsService

// RunServiceFromConfig loads runtime dependencies and runs under Windows SCM.
func RunServiceFromConfig(configPath string) error {
	return RunServiceFromConfigWithOptions(configPath, RuntimeOptions{})
}

// RunServiceFromConfigWithOptions loads runtime dependencies and runs under Windows SCM.
func RunServiceFromConfigWithOptions(configPath string, opts RuntimeOptions) error {
	rt, err := InitFromConfigPathWithOptions(configPath, opts)
	if err != nil {
		return err
	}
	defer rt.Close()

	d, err := BuildDaemon(rt)
	if err != nil {
		return err
	}
	return runWindowsService(d)
}

// RunConsoleFromConfig runs the daemon in the foreground for debugging.
func RunConsoleFromConfig(configPath string) error {
	return fmt.Errorf("console mode is not implemented")
}
