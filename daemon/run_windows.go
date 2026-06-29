//go:build windows

package daemon

import "fmt"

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

	component, err := buildServiceComponent(rt)
	if err != nil {
		return err
	}
	return RunWindowsService(NewService(component))
}

// RunConsoleFromConfig runs the daemon in the foreground for debugging.
func RunConsoleFromConfig(configPath string) error {
	return fmt.Errorf("console mode is not implemented")
}
