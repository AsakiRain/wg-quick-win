package daemon

import (
	"errors"
	"strings"
	"testing"
)

type fakeRunner struct {
	calls   [][]string
	outputs map[string][]byte
	errors  map[string]error
}

func (f *fakeRunner) key(name string, args ...string) string {
	return name + "|" + strings.Join(args, " ")
}

func (f *fakeRunner) Run(name string, args ...string) ([]byte, error) {
	call := append([]string{name}, args...)
	f.calls = append(f.calls, call)
	k := f.key(name, args...)
	return f.outputs[k], f.errors[k]
}

func useRunner(r runner, fn func()) {
	orig := cmdRunner
	cmdRunner = r
	defer func() { cmdRunner = orig }()
	fn()
}

func TestIsInstalled(t *testing.T) {
	f := &fakeRunner{outputs: map[string][]byte{}, errors: map[string]error{}}
	f.outputs[f.key("sc.exe", "query", serviceName)] = []byte("SERVICE_NAME: wg-quick-win")

	useRunner(f, func() {
		ok, err := IsInstalled()
		if err != nil {
			t.Fatalf("IsInstalled error: %v", err)
		}
		if !ok {
			t.Fatal("expected installed=true")
		}
	})
}

func TestIsInstalledNotExist(t *testing.T) {
	f := &fakeRunner{outputs: map[string][]byte{}, errors: map[string]error{}}
	f.outputs[f.key("sc.exe", "query", serviceName)] = []byte("[SC] OpenService FAILED 1060: The specified service does not exist as an installed service.")
	f.errors[f.key("sc.exe", "query", serviceName)] = errors.New("exit status 1060")

	useRunner(f, func() {
		ok, err := IsInstalled()
		if err != nil {
			t.Fatalf("IsInstalled error: %v", err)
		}
		if ok {
			t.Fatal("expected installed=false")
		}
	})
}

func TestInstallAndUninstall(t *testing.T) {
	f := &fakeRunner{outputs: map[string][]byte{}, errors: map[string]error{}}
	// first query => not exist
	f.outputs[f.key("sc.exe", "query", serviceName)] = []byte("[SC] OpenService FAILED 1060")
	f.errors[f.key("sc.exe", "query", serviceName)] = errors.New("exit status 1060")

	useRunner(f, func() {
		if err := Install("C:/conf/wg-quick-win.conf"); err != nil {
			t.Fatalf("Install error: %v", err)
		}
	})

	// simulate installed now
	f.errors[f.key("sc.exe", "query", serviceName)] = nil
	f.outputs[f.key("sc.exe", "query", serviceName)] = []byte("SERVICE_NAME")

	useRunner(f, func() {
		if err := Uninstall(); err != nil {
			t.Fatalf("Uninstall error: %v", err)
		}
	})

	if len(f.calls) == 0 {
		t.Fatal("expected runner calls")
	}
}

func TestStartAndStopService(t *testing.T) {
	f := &fakeRunner{outputs: map[string][]byte{}, errors: map[string]error{}}

	useRunner(f, func() {
		if err := StartService(); err != nil {
			t.Fatalf("StartService error: %v", err)
		}
		if err := StopService(); err != nil {
			t.Fatalf("StopService error: %v", err)
		}
	})

	if len(f.calls) != 2 {
		t.Fatalf("expected two runner calls, got %d", len(f.calls))
	}
	if strings.Join(f.calls[0], " ") != "sc.exe start "+serviceName {
		t.Fatalf("unexpected start call: %#v", f.calls[0])
	}
	if strings.Join(f.calls[1], " ") != "sc.exe stop "+serviceName {
		t.Fatalf("unexpected stop call: %#v", f.calls[1])
	}
}
