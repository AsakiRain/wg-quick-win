//go:build !windows

package wireguard

func newNetworkProfileTracker(string) networkProfileTracker {
	return nil
}
