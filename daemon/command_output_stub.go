//go:build !windows

package daemon

func decodeCommandOutput(out []byte) string {
	return string(out)
}
