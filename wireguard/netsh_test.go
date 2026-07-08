package wireguard

import (
	"errors"
	"net"
	"reflect"
	"strings"
	"testing"
)

type fakeRunner struct {
	calls   [][]string
	failAt  int
	failErr error
	failOut []byte
}

func (f *fakeRunner) Run(name string, args ...string) ([]byte, error) {
	call := append([]string{name}, args...)
	f.calls = append(f.calls, call)
	if f.failAt > 0 && len(f.calls) == f.failAt {
		if f.failErr == nil {
			f.failErr = errors.New("boom")
		}
		return f.failOut, f.failErr
	}
	return nil, nil
}

func withRunner(r cmdRunner, fn func()) {
	orig := commandRunner
	commandRunner = r
	defer func() { commandRunner = orig }()
	fn()
}

func TestSetIPAddress(t *testing.T) {
	f := &fakeRunner{}
	withRunner(f, func() {
		if err := SetIPAddress("wg0", "10.0.0.2", "255.255.255.0"); err != nil {
			t.Fatalf("SetIPAddress failed: %v", err)
		}
	})

	if len(f.calls) != 1 || f.calls[0][0] != "powershell.exe" {
		t.Fatalf("unexpected call: %#v", f.calls)
	}
	script := f.calls[0][5]
	for _, want := range []string{"$iface='wg0'", "$ip='10.0.0.2'", "$prefix=24", "New-NetIPAddress"} {
		if !strings.Contains(script, want) {
			t.Fatalf("address script missing %q: %s", want, script)
		}
	}
}

func TestSetMTU(t *testing.T) {
	f := &fakeRunner{}
	withRunner(f, func() {
		if err := SetMTU("wg0", 1420); err != nil {
			t.Fatalf("SetMTU failed: %v", err)
		}
	})

	want := []string{"netsh", "interface", "ipv4", "set", "subinterface", `"wg0"`, "mtu=1420", "store=active"}
	if len(f.calls) != 1 || !reflect.DeepEqual(f.calls[0], want) {
		t.Fatalf("unexpected call: %#v", f.calls)
	}
}

func TestAddDeleteRoute(t *testing.T) {
	f := &fakeRunner{}
	withRunner(f, func() {
		if err := AddRoute("0.0.0.0/0", "wg0", 5); err != nil {
			t.Fatalf("AddRoute failed: %v", err)
		}
		if err := DeleteRoute("0.0.0.0/0", "wg0"); err != nil {
			t.Fatalf("DeleteRoute failed: %v", err)
		}
	})

	if len(f.calls) != 2 {
		t.Fatalf("unexpected calls: %#v", f.calls)
	}
}

func TestSetDNS(t *testing.T) {
	f := &fakeRunner{}
	withRunner(f, func() {
		dns := []net.IP{net.ParseIP("1.1.1.1"), net.ParseIP("8.8.8.8")}
		if err := SetDNS("wg0", dns); err != nil {
			t.Fatalf("SetDNS failed: %v", err)
		}
	})

	if len(f.calls) != 2 {
		t.Fatalf("expected 2 calls, got %d", len(f.calls))
	}
	firstWant := []string{"netsh", "interface", "ipv4", "set", "dnsservers", `name="wg0"`, "static", "1.1.1.1", "primary", "validate=no"}
	if !reflect.DeepEqual(f.calls[0], firstWant) {
		t.Fatalf("unexpected first call: %#v", f.calls[0])
	}
}

func TestNetshQuotesInterfaceNames(t *testing.T) {
	f := &fakeRunner{}
	withRunner(f, func() {
		if err := SetIPAddress("wg-icu", "100.64.9.38", "255.255.255.255"); err != nil {
			t.Fatalf("SetIPAddress failed: %v", err)
		}
		if err := AddRoute("100.64.0.0/10", "wg-icu", 0); err != nil {
			t.Fatalf("AddRoute failed: %v", err)
		}
	})
	if got := f.calls[0][5]; !strings.Contains(got, "$iface='wg-icu'") {
		t.Fatalf("address script should contain quoted interface name, got %q", got)
	}
	if got := f.calls[1][6]; got != `interface="wg-icu"` {
		t.Fatalf("route interface name should be quoted, got %q", got)
	}
}

func TestNetshValidationAndError(t *testing.T) {
	if err := SetIPAddress("", "1", "1"); err == nil {
		t.Fatal("expected validation error")
	}
	if err := SetMTU("wg0", 0); err == nil {
		t.Fatal("expected mtu validation error")
	}
	if err := SetDNS("wg0", nil); err == nil {
		t.Fatal("expected dns validation error")
	}

	f := &fakeRunner{failAt: 1, failErr: errors.New("x")}
	withRunner(f, func() {
		if err := SetMTU("wg0", 1400); err == nil {
			t.Fatal("expected command error")
		}
	})
}
