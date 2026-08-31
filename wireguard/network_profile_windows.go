//go:build windows

package wireguard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const networkListRegistryBase = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\NetworkList`

const (
	clsctxAll         = 0x17
	nlmEnumNetworkAll = 0x3
	sFalse            = 0x1
)

var (
	ole32NetworkProfile    = windows.NewLazySystemDLL("ole32.dll")
	oleaut32NetworkProfile = windows.NewLazySystemDLL("oleaut32.dll")
	procCoCreateInstance   = ole32NetworkProfile.NewProc("CoCreateInstance")
	procSysAllocString     = oleaut32NetworkProfile.NewProc("SysAllocString")
	procSysFreeString      = oleaut32NetworkProfile.NewProc("SysFreeString")
	clsidNetworkList       = windows.GUID{Data1: 0xDCB00C01, Data2: 0x570F, Data3: 0x4A9B, Data4: [8]byte{0x8D, 0x69, 0x19, 0x9F, 0xDB, 0xA5, 0x72, 0x3B}}
	iidNetworkList         = windows.GUID{Data1: 0xDCB00000, Data2: 0x570F, Data3: 0x4A9B, Data4: [8]byte{0x8D, 0x69, 0x19, 0x9F, 0xDB, 0xA5, 0x72, 0x3B}}
)

type comObject struct {
	vtbl *[32]uintptr
}

func newNetworkProfileTracker(stateDir string) networkProfileTracker {
	if strings.TrimSpace(stateDir) == "" {
		return nil
	}
	return &persistentNetworkProfileTracker{
		stateDir:         stateDir,
		listAdapters:     listWindowsNetworkAdapters,
		listDescriptions: listWindowsNetworkProfileDescriptions,
		getDescription:   getWindowsNetworkProfileDescription,
		setDescription:   setWindowsNetworkProfileDescription,
		deleteProfile:    deleteWindowsNetworkProfile,
	}
}

func listWindowsNetworkAdapters() ([]networkAdapterIdentity, error) {
	flags := uint32(windows.GAA_FLAG_SKIP_UNICAST |
		windows.GAA_FLAG_SKIP_ANYCAST |
		windows.GAA_FLAG_SKIP_MULTICAST |
		windows.GAA_FLAG_SKIP_DNS_SERVER |
		windows.GAA_FLAG_INCLUDE_ALL_INTERFACES)
	var size uint32
	err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, nil, &size)
	if err != nil && !errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
		return nil, err
	}
	if size == 0 {
		return nil, nil
	}

	buffer := make([]byte, size)
	first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buffer[0]))
	if err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, first, &size); err != nil {
		return nil, err
	}

	profileByAdapter, err := listConnectedNetworkProfiles()
	if err != nil {
		return nil, err
	}

	var adapters []networkAdapterIdentity
	for adapter := first; adapter != nil; adapter = adapter.Next {
		if adapter.FriendlyName == nil || adapter.AdapterName == nil {
			continue
		}
		adapterGUID := windows.BytePtrToString(adapter.AdapterName)
		adapters = append(adapters, networkAdapterIdentity{
			InterfaceName: windows.UTF16PtrToString(adapter.FriendlyName),
			AdapterGUID:   adapterGUID,
			ProfileGUID:   profileByAdapter[strings.ToLower(adapterGUID)],
		})
	}
	return adapters, nil
}

func listConnectedNetworkProfiles() (map[string]string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	initialized := false
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err == nil || errors.Is(err, syscall.Errno(sFalse)) {
		initialized = true
	} else if !errors.Is(err, syscall.Errno(windows.RPC_E_CHANGED_MODE)) {
		return nil, fmt.Errorf("初始化 Network List Manager COM 失败: %w", err)
	}
	if initialized {
		defer windows.CoUninitialize()
	}

	manager, err := createNetworkListManager()
	if err != nil {
		return nil, err
	}
	defer manager.release()

	var networks *comObject
	if err := manager.call(7, nlmEnumNetworkAll, uintptr(unsafe.Pointer(&networks))); err != nil {
		return nil, fmt.Errorf("枚举已连接网络失败: %w", err)
	}
	if networks == nil {
		return map[string]string{}, nil
	}
	defer networks.release()

	profiles := make(map[string]string)
	for {
		var network *comObject
		var fetched uint32
		hr := networks.callRaw(8, 1, uintptr(unsafe.Pointer(&network)), uintptr(unsafe.Pointer(&fetched)))
		if hr == sFalse || fetched == 0 {
			break
		}
		if err := checkHRESULT(hr); err != nil {
			return nil, fmt.Errorf("读取 Network List 项失败: %w", err)
		}
		if network == nil {
			continue
		}
		profileGUID, err := network.networkID()
		if err != nil {
			network.release()
			return nil, err
		}
		connections, err := network.networkConnections()
		if err != nil {
			network.release()
			return nil, err
		}
		for {
			var connection *comObject
			var connectionFetched uint32
			hr := connections.callRaw(8, 1, uintptr(unsafe.Pointer(&connection)), uintptr(unsafe.Pointer(&connectionFetched)))
			if hr == sFalse || connectionFetched == 0 {
				break
			}
			if err := checkHRESULT(hr); err != nil {
				connections.release()
				network.release()
				return nil, fmt.Errorf("读取 Network Connection 项失败: %w", err)
			}
			if connection == nil {
				continue
			}
			adapterGUID, err := connection.adapterID()
			connection.release()
			if err != nil {
				connections.release()
				network.release()
				return nil, err
			}
			profiles[strings.ToLower(adapterGUID.String())] = profileGUID.String()
		}
		connections.release()
		network.release()
	}
	return profiles, nil
}

func createNetworkListManager() (*comObject, error) {
	var manager *comObject
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidNetworkList)),
		0,
		clsctxAll,
		uintptr(unsafe.Pointer(&iidNetworkList)),
		uintptr(unsafe.Pointer(&manager)),
	)
	if err := checkHRESULT(hr); err != nil {
		return nil, fmt.Errorf("创建 Network List Manager 失败: %w", err)
	}
	if manager == nil {
		return nil, errors.New("创建 Network List Manager 返回空对象")
	}
	return manager, nil
}

func (o *comObject) call(index int, args ...uintptr) error {
	return checkHRESULT(o.callRaw(index, args...))
}

func (o *comObject) callRaw(index int, args ...uintptr) uintptr {
	callArgs := make([]uintptr, 1, len(args)+1)
	callArgs[0] = uintptr(unsafe.Pointer(o))
	callArgs = append(callArgs, args...)
	hr, _, _ := syscall.SyscallN(o.vtbl[index], callArgs...)
	return hr
}

func (o *comObject) release() {
	if o != nil {
		o.callRaw(2)
	}
}

func (o *comObject) networkID() (windows.GUID, error) {
	var guid windows.GUID
	if err := o.call(11, uintptr(unsafe.Pointer(&guid))); err != nil {
		return guid, fmt.Errorf("读取 Network/Profile GUID 失败: %w", err)
	}
	return guid, nil
}

func (o *comObject) networkConnections() (*comObject, error) {
	var connections *comObject
	if err := o.call(13, uintptr(unsafe.Pointer(&connections))); err != nil {
		return nil, fmt.Errorf("枚举 Network Connections 失败: %w", err)
	}
	if connections == nil {
		return nil, errors.New("枚举 Network Connections 返回空对象")
	}
	return connections, nil
}

func (o *comObject) adapterID() (windows.GUID, error) {
	var guid windows.GUID
	if err := o.call(12, uintptr(unsafe.Pointer(&guid))); err != nil {
		return guid, fmt.Errorf("读取 Adapter GUID 失败: %w", err)
	}
	return guid, nil
}

func setWindowsNetworkProfileDescription(profileGUID, description string) error {
	target, err := windows.GUIDFromString(profileGUID)
	if err != nil {
		return fmt.Errorf("无效的 Profile GUID %q", profileGUID)
	}
	value, err := windows.UTF16PtrFromString(description)
	if err != nil {
		return fmt.Errorf("编码 Network Profile Description 失败: %w", err)
	}
	bstr, _, _ := procSysAllocString.Call(uintptr(unsafe.Pointer(value)))
	if bstr == 0 {
		return errors.New("分配 Network Profile Description 失败")
	}
	defer procSysFreeString.Call(bstr)

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initialized := false
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err == nil || errors.Is(err, syscall.Errno(sFalse)) {
		initialized = true
	} else if !errors.Is(err, syscall.Errno(windows.RPC_E_CHANGED_MODE)) {
		return fmt.Errorf("初始化 Network List Manager COM 失败: %w", err)
	}
	if initialized {
		defer windows.CoUninitialize()
	}

	manager, err := createNetworkListManager()
	if err != nil {
		return err
	}
	defer manager.release()
	var networks *comObject
	if err := manager.call(7, nlmEnumNetworkAll, uintptr(unsafe.Pointer(&networks))); err != nil {
		return fmt.Errorf("枚举 Network Profile 失败: %w", err)
	}
	if networks == nil {
		return os.ErrNotExist
	}
	defer networks.release()
	for {
		var network *comObject
		var fetched uint32
		hr := networks.callRaw(8, 1, uintptr(unsafe.Pointer(&network)), uintptr(unsafe.Pointer(&fetched)))
		if hr == sFalse || fetched == 0 {
			break
		}
		if err := checkHRESULT(hr); err != nil {
			return fmt.Errorf("读取 Network List 项失败: %w", err)
		}
		if network == nil {
			continue
		}
		id, idErr := network.networkID()
		if idErr == nil && id == target {
			setErr := network.call(10, bstr)
			network.release()
			if setErr != nil {
				return fmt.Errorf("设置 Network Profile Description 失败: %w", setErr)
			}
			return nil
		}
		network.release()
		if idErr != nil {
			return idErr
		}
	}
	return os.ErrNotExist
}

func listWindowsNetworkProfileDescriptions() ([]networkProfileDescriptionRecord, error) {
	path := filepath.Join(networkListRegistryBase, "Profiles")
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	names, err := key.ReadSubKeyNames(-1)
	key.Close()
	if err != nil {
		return nil, err
	}
	records := make([]networkProfileDescriptionRecord, 0, len(names))
	for _, name := range names {
		description, err := getWindowsNetworkProfileDescription(name)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		records = append(records, networkProfileDescriptionRecord{ProfileGUID: name, Description: description})
	}
	return records, nil
}

func getWindowsNetworkProfileDescription(profileGUID string) (string, error) {
	if _, err := windows.GUIDFromString(profileGUID); err != nil {
		return "", fmt.Errorf("无效的 Profile GUID %q", profileGUID)
	}
	path := filepath.Join(networkListRegistryBase, "Profiles", profileGUID)
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return "", err
	}
	defer key.Close()
	description, _, err := key.GetStringValue("Description")
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	return description, err
}

func checkHRESULT(result uintptr) error {
	hr := int32(uint32(result))
	if hr < 0 {
		return fmt.Errorf("HRESULT 0x%08X", uint32(hr))
	}
	return nil
}

func deleteWindowsNetworkProfile(profileGUID string) error {
	if _, err := windows.GUIDFromString(profileGUID); err != nil {
		return fmt.Errorf("无效的 Profile GUID %q", profileGUID)
	}

	var errs []error
	for _, group := range []string{"Managed", "Unmanaged"} {
		path := filepath.Join(networkListRegistryBase, "Signatures", group)
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE|registry.WOW64_64KEY)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, fmt.Errorf("打开 %s signatures 失败: %w", group, err))
			}
			continue
		}
		names, err := key.ReadSubKeyNames(-1)
		key.Close()
		if err != nil {
			errs = append(errs, fmt.Errorf("枚举 %s signatures 失败: %w", group, err))
			continue
		}
		for _, name := range names {
			signaturePath := filepath.Join(path, name)
			signature, err := registry.OpenKey(registry.LOCAL_MACHINE, signaturePath, registry.QUERY_VALUE|registry.WOW64_64KEY)
			if err != nil {
				continue
			}
			linkedProfile, _, valueErr := signature.GetStringValue("ProfileGuid")
			signature.Close()
			if valueErr != nil || !strings.EqualFold(strings.TrimSpace(linkedProfile), strings.TrimSpace(profileGUID)) {
				continue
			}
			if err := registry.DeleteKey(registry.LOCAL_MACHINE, signaturePath); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, fmt.Errorf("删除 %s signature %s 失败: %w", group, name, err))
			}
		}
	}

	profilePath := filepath.Join(networkListRegistryBase, "Profiles", profileGUID)
	if err := registry.DeleteKey(registry.LOCAL_MACHINE, profilePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, fmt.Errorf("删除 profile key 失败: %w", err))
	}
	return errors.Join(errs...)
}
