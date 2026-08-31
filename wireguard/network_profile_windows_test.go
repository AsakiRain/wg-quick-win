//go:build windows

package wireguard

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestListWindowsNetworkAdaptersReturnsGUIDs(t *testing.T) {
	adapters, err := listWindowsNetworkAdapters()
	if err != nil {
		t.Fatalf("list adapters failed: %v", err)
	}
	if len(adapters) == 0 {
		t.Fatal("expected at least one Windows network adapter")
	}
	for _, adapter := range adapters {
		t.Logf("interface=%s adapter=%s profile=%s", adapter.InterfaceName, adapter.AdapterGUID, adapter.ProfileGUID)
		if adapter.InterfaceName == "" {
			t.Fatal("adapter friendly name is empty")
		}
		if _, err := windows.GUIDFromString(adapter.AdapterGUID); err != nil {
			t.Fatalf("adapter %q has invalid GUID %q: %v", adapter.InterfaceName, adapter.AdapterGUID, err)
		}
		if adapter.ProfileGUID == "" {
			continue
		}
		if _, err := windows.GUIDFromString(adapter.ProfileGUID); err != nil {
			t.Fatalf("adapter %q has invalid profile GUID %q: %v", adapter.InterfaceName, adapter.ProfileGUID, err)
		}
	}
}
