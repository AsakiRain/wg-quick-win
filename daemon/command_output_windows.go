//go:build windows

package daemon

import (
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

func decodeCommandOutput(out []byte) string {
	if len(out) == 0 {
		return ""
	}
	if utf8.Valid(out) {
		return string(out)
	}
	return decodeCommandOutputCodePage(out, windows.GetACP())
}

func decodeCommandOutputCodePage(out []byte, codePage uint32) string {
	if len(out) == 0 {
		return ""
	}
	n, err := windows.MultiByteToWideChar(codePage, 0, &out[0], int32(len(out)), nil, 0)
	if err != nil || n == 0 {
		return string(out)
	}
	buf := make([]uint16, n)
	n, err = windows.MultiByteToWideChar(codePage, 0, &out[0], int32(len(out)), &buf[0], int32(len(buf)))
	if err != nil || n == 0 {
		return string(out)
	}
	return string(utf16.Decode(buf[:n]))
}
