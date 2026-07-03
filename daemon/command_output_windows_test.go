//go:build windows

package daemon

import "testing"

func TestDecodeCommandOutputCodePage(t *testing.T) {
	got := decodeCommandOutputCodePage([]byte{0xca, 0xa7, 0xb0, 0xdc}, 936)
	if got != "失败" {
		t.Fatalf("unexpected decoded output: %q", got)
	}
}
