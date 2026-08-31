package wireguard

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

const (
	testAdapterGUID = "{1287F56D-8026-4197-8F50-78D4749E8D7D}"
	testProfileGUID = "{911F30D4-6639-4E3A-B2C9-E6F7587569D3}"
)

func TestNetworkProfileTrackerCaptureLoadAndCleanup(t *testing.T) {
	active := true
	var deleted string
	tracker := &persistentNetworkProfileTracker{
		stateDir: t.TempDir(),
		listAdapters: func() ([]networkAdapterIdentity, error) {
			if !active {
				return nil, nil
			}
			return []networkAdapterIdentity{{
				InterfaceName: "wg0",
				AdapterGUID:   testAdapterGUID,
				ProfileGUID:   testProfileGUID,
			}}, nil
		},
		deleteProfile: func(profileGUID string) error {
			deleted = profileGUID
			return nil
		},
	}

	identity, err := tracker.Capture("WG0", 0)
	if err != nil {
		t.Fatalf("capture failed: %v", err)
	}
	if identity.AdapterGUID != testAdapterGUID || identity.ProfileGUID != testProfileGUID {
		t.Fatalf("unexpected identity: %#v", identity)
	}
	loaded, err := tracker.LoadCurrent("wg0")
	if err != nil {
		t.Fatalf("load current failed: %v", err)
	}
	if loaded.AdapterGUID != testAdapterGUID {
		t.Fatalf("unexpected loaded identity: %#v", loaded)
	}

	active = false
	if err := tracker.Cleanup(identity, 0); err != nil {
		t.Fatalf("cleanup failed: %v", err)
	}
	if deleted != testProfileGUID {
		t.Fatalf("wrong profile deleted: %q", deleted)
	}
	if _, err := os.Stat(tracker.statePath(testAdapterGUID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state file should be removed, got %v", err)
	}
}

func TestNetworkProfileTrackerWaitsForAdapterRemoval(t *testing.T) {
	calls := 0
	tracker := &persistentNetworkProfileTracker{
		stateDir: t.TempDir(),
		listAdapters: func() ([]networkAdapterIdentity, error) {
			calls++
			if calls == 1 {
				return []networkAdapterIdentity{{AdapterGUID: testAdapterGUID, ProfileGUID: testProfileGUID}}, nil
			}
			return nil, nil
		},
		deleteProfile: func(string) error { return nil },
		sleep:         func(time.Duration) {},
	}
	identity := &networkProfileIdentity{AdapterGUID: testAdapterGUID, ProfileGUID: testProfileGUID}
	if err := tracker.Cleanup(identity, time.Second); err != nil {
		t.Fatalf("cleanup failed: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected one retry, got %d calls", calls)
	}
}

func TestNetworkProfileTrackerWaitsForAdapterAppearance(t *testing.T) {
	calls := 0
	tracker := &persistentNetworkProfileTracker{
		stateDir: t.TempDir(),
		listAdapters: func() ([]networkAdapterIdentity, error) {
			calls++
			if calls == 1 {
				return nil, nil
			}
			return []networkAdapterIdentity{{
				InterfaceName: "wg0",
				AdapterGUID:   testAdapterGUID,
				ProfileGUID:   testProfileGUID,
			}}, nil
		},
		deleteProfile: func(string) error { return nil },
		sleep:         func(time.Duration) {},
	}
	identity, err := tracker.Capture("wg0", time.Second)
	if err != nil {
		t.Fatalf("capture failed: %v", err)
	}
	if calls != 2 || identity.AdapterGUID != testAdapterGUID {
		t.Fatalf("capture did not wait for adapter: calls=%d identity=%#v", calls, identity)
	}
}

func TestNetworkProfileTrackerKeepsSharedProfile(t *testing.T) {
	deleted := false
	tracker := &persistentNetworkProfileTracker{
		stateDir: t.TempDir(),
		listAdapters: func() ([]networkAdapterIdentity, error) {
			return []networkAdapterIdentity{{
				AdapterGUID: "{AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA}",
				ProfileGUID: testProfileGUID,
			}}, nil
		},
		deleteProfile: func(string) error {
			deleted = true
			return nil
		},
	}
	identity := &networkProfileIdentity{AdapterGUID: testAdapterGUID, ProfileGUID: testProfileGUID}
	err := tracker.Cleanup(identity, 0)
	if err == nil || !strings.Contains(err.Error(), "仍被其他活动网卡使用") {
		t.Fatalf("expected shared-profile error, got %v", err)
	}
	if deleted {
		t.Fatal("shared profile must not be deleted")
	}
}

func TestNetworkProfileTrackerKeepsProfileWhileAdapterExists(t *testing.T) {
	tracker := &persistentNetworkProfileTracker{
		stateDir: t.TempDir(),
		listAdapters: func() ([]networkAdapterIdentity, error) {
			return []networkAdapterIdentity{{AdapterGUID: testAdapterGUID, ProfileGUID: testProfileGUID}}, nil
		},
		deleteProfile: func(string) error {
			t.Fatal("active profile must not be deleted")
			return nil
		},
	}
	identity := &networkProfileIdentity{AdapterGUID: testAdapterGUID, ProfileGUID: testProfileGUID}
	err := tracker.Cleanup(identity, 0)
	if err == nil || !strings.Contains(err.Error(), "尚未移除") {
		t.Fatalf("expected active-adapter error, got %v", err)
	}
}

func TestNetworkProfileDescriptionRoundTripAndTamperDetection(t *testing.T) {
	identity := &networkProfileIdentity{
		InterfaceName: "wg-测试",
		AdapterGUID:   testAdapterGUID,
		ProfileGUID:   testProfileGUID,
	}
	description := networkProfileDescription(identity)
	if !strings.HasPrefix(description, networkProfileDescriptionMagic) {
		t.Fatalf("missing magic prefix: %q", description)
	}
	parsed, err := parseNetworkProfileDescription(description)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if parsed.InterfaceName != identity.InterfaceName || !equalGUID(parsed.AdapterGUID, identity.AdapterGUID) || !equalGUID(parsed.ProfileGUID, identity.ProfileGUID) {
		t.Fatalf("unexpected parsed identity: %#v", parsed)
	}
	tampered := strings.Replace(description, testProfileGUID, "{811F30D4-6639-4E3A-B2C9-E6F7587569D3}", 1)
	if _, err := parseNetworkProfileDescription(tampered); err == nil {
		t.Fatal("tampered marker should be rejected")
	}
}

func TestNetworkProfileTrackerCaptureWritesDescriptionMarker(t *testing.T) {
	var profileGUID, description string
	tracker := &persistentNetworkProfileTracker{
		stateDir: t.TempDir(),
		listAdapters: func() ([]networkAdapterIdentity, error) {
			return []networkAdapterIdentity{{InterfaceName: "wg0", AdapterGUID: testAdapterGUID, ProfileGUID: testProfileGUID}}, nil
		},
		setDescription: func(profile, value string) error {
			profileGUID, description = profile, value
			return nil
		},
		deleteProfile: func(string) error { return nil },
	}
	identity, err := tracker.Capture("wg0", 0)
	if err != nil {
		t.Fatalf("capture failed: %v", err)
	}
	if !equalGUID(profileGUID, testProfileGUID) || description != networkProfileDescription(identity) {
		t.Fatalf("unexpected marker write: profile=%q description=%q", profileGUID, description)
	}
}

func TestNetworkProfileTrackerKeepsProfileWhenDescriptionEdited(t *testing.T) {
	deleted := false
	tracker := &persistentNetworkProfileTracker{
		stateDir:     t.TempDir(),
		listAdapters: func() ([]networkAdapterIdentity, error) { return nil, nil },
		getDescription: func(string) (string, error) {
			return "user edited this description", nil
		},
		deleteProfile: func(string) error {
			deleted = true
			return nil
		},
	}
	identity := &networkProfileIdentity{InterfaceName: "wg0", AdapterGUID: testAdapterGUID, ProfileGUID: testProfileGUID}
	if err := tracker.save(identity); err != nil {
		t.Fatal(err)
	}
	err := tracker.Cleanup(identity, 0)
	if err == nil || !strings.Contains(err.Error(), "Description 标记已被修改") {
		t.Fatalf("expected ownership error, got %v", err)
	}
	if deleted {
		t.Fatal("edited profile must not be deleted")
	}
	if _, err := os.Stat(tracker.statePath(testAdapterGUID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("revoked state should be removed, got %v", err)
	}
}

func TestNetworkProfileTrackerReconcileDeletesOnlyValidOrphan(t *testing.T) {
	valid := &networkProfileIdentity{InterfaceName: "wg0", AdapterGUID: testAdapterGUID, ProfileGUID: testProfileGUID}
	active := &networkProfileIdentity{
		InterfaceName: "wg1",
		AdapterGUID:   "{AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA}",
		ProfileGUID:   "{BBBBBBBB-BBBB-4BBB-8BBB-BBBBBBBBBBBB}",
	}
	copiedProfile := "{CCCCCCCC-CCCC-4CCC-8CCC-CCCCCCCCCCCC}"
	descriptions := map[string]string{
		valid.ProfileGUID:  networkProfileDescription(valid),
		active.ProfileGUID: networkProfileDescription(active),
		copiedProfile:      networkProfileDescription(valid),
	}
	var deleted []string
	tracker := &persistentNetworkProfileTracker{
		stateDir: t.TempDir(),
		listAdapters: func() ([]networkAdapterIdentity, error) {
			return []networkAdapterIdentity{{InterfaceName: active.InterfaceName, AdapterGUID: active.AdapterGUID, ProfileGUID: active.ProfileGUID}}, nil
		},
		listDescriptions: func() ([]networkProfileDescriptionRecord, error) {
			return []networkProfileDescriptionRecord{
				{ProfileGUID: valid.ProfileGUID, Description: descriptions[valid.ProfileGUID]},
				{ProfileGUID: active.ProfileGUID, Description: descriptions[active.ProfileGUID]},
				{ProfileGUID: copiedProfile, Description: descriptions[copiedProfile]},
				{ProfileGUID: "{DDDDDDDD-DDDD-4DDD-8DDD-DDDDDDDDDDDD}", Description: "user profile"},
			}, nil
		},
		getDescription: func(profileGUID string) (string, error) { return descriptions[profileGUID], nil },
		deleteProfile: func(profileGUID string) error {
			deleted = append(deleted, profileGUID)
			return nil
		},
		sleep: func(time.Duration) {},
	}
	result, err := tracker.Reconcile(time.Second)
	if err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if result.Marked != 3 || result.Active != 1 || result.Deleted != 1 || result.Invalid != 1 {
		t.Fatalf("unexpected result: %#v", result)
	}
	if len(deleted) != 1 || !equalGUID(deleted[0], valid.ProfileGUID) {
		t.Fatalf("unexpected deletions: %#v", deleted)
	}
}
