package wireguard

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const networkProfileDescriptionMagic = "DO_NOT_EDIT:WG_QUICK_WIN_NETPROFILE:v1:"

var errNetworkProfileCleanupDeferred = errors.New("Network Profile 清理已延后")

type networkProfileIdentity struct {
	InterfaceName string `json:"interface_name"`
	AdapterGUID   string `json:"adapter_guid"`
	ProfileGUID   string `json:"profile_guid"`
}

type networkAdapterIdentity struct {
	InterfaceName string
	AdapterGUID   string
	ProfileGUID   string
}

type networkProfileDescriptionRecord struct {
	ProfileGUID string
	Description string
}

// NetworkProfileReconcileResult summarizes startup cleanup of orphaned userspace profiles.
type NetworkProfileReconcileResult struct {
	Marked  int
	Active  int
	Deleted int
	Invalid int
}

type networkProfileTracker interface {
	Capture(interfaceName string, timeout time.Duration) (*networkProfileIdentity, error)
	LoadCurrent(interfaceName string) (*networkProfileIdentity, error)
	Cleanup(identity *networkProfileIdentity, timeout time.Duration) error
}

type networkProfileReconciler interface {
	Reconcile(timeout time.Duration) (NetworkProfileReconcileResult, error)
}

type persistentNetworkProfileTracker struct {
	stateDir         string
	listAdapters     func() ([]networkAdapterIdentity, error)
	listDescriptions func() ([]networkProfileDescriptionRecord, error)
	getDescription   func(profileGUID string) (string, error)
	setDescription   func(profileGUID, description string) error
	deleteProfile    func(profileGUID string) error
	sleep            func(time.Duration)
}

func (t *persistentNetworkProfileTracker) Capture(interfaceName string, timeout time.Duration) (*networkProfileIdentity, error) {
	if t == nil || t.listAdapters == nil {
		return nil, errors.New("Network Profile tracker 不可用")
	}
	interfaceName = strings.TrimSpace(interfaceName)
	if interfaceName == "" {
		return nil, errors.New("interface name is required")
	}

	deadline := time.Now().Add(timeout)
	for {
		adapters, err := t.listAdapters()
		if err != nil {
			return nil, fmt.Errorf("枚举 Windows 网卡失败: %w", err)
		}
		adapter, found := findAdapterByName(adapters, interfaceName)
		if !found {
			if timeout <= 0 || time.Now().After(deadline) {
				return nil, fmt.Errorf("等待 Windows 网卡 %s 出现超时", interfaceName)
			}
			t.sleepFor(100 * time.Millisecond)
			continue
		}
		if !isZeroGUID(adapter.AdapterGUID) && !isZeroGUID(adapter.ProfileGUID) {
			identity := &networkProfileIdentity{
				InterfaceName: adapter.InterfaceName,
				AdapterGUID:   adapter.AdapterGUID,
				ProfileGUID:   adapter.ProfileGUID,
			}
			if t.setDescription != nil {
				if err := t.setDescription(identity.ProfileGUID, networkProfileDescription(identity)); err != nil {
					return identity, fmt.Errorf("写入 Network Profile 所有权标记失败: %w", err)
				}
			}
			if err := t.save(identity); err != nil {
				return identity, err
			}
			return identity, nil
		}
		if timeout <= 0 || time.Now().After(deadline) {
			return nil, fmt.Errorf("网卡 %s 尚未获得有效的 Adapter GUID 和 Network Profile GUID", interfaceName)
		}
		t.sleepFor(100 * time.Millisecond)
	}
}

func (t *persistentNetworkProfileTracker) LoadCurrent(interfaceName string) (*networkProfileIdentity, error) {
	if t == nil || t.listAdapters == nil {
		return nil, errors.New("Network Profile tracker 不可用")
	}
	adapters, err := t.listAdapters()
	if err != nil {
		return nil, fmt.Errorf("枚举 Windows 网卡失败: %w", err)
	}
	adapter, found := findAdapterByName(adapters, interfaceName)
	if !found || isZeroGUID(adapter.AdapterGUID) {
		return nil, os.ErrNotExist
	}
	identity, err := t.loadByAdapterGUID(adapter.AdapterGUID)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(identity.InterfaceName, interfaceName) || !equalGUID(identity.ProfileGUID, adapter.ProfileGUID) {
		return nil, errors.New("已保存的 Network Profile 映射与当前网卡不一致")
	}
	if t.getDescription != nil {
		description, err := t.getDescription(identity.ProfileGUID)
		if err != nil {
			return nil, fmt.Errorf("读取 Network Profile Description 失败: %w", err)
		}
		expected := networkProfileDescription(identity)
		if description != expected {
			if strings.TrimSpace(description) != "" {
				return nil, errors.New("Network Profile Description 已被修改，拒绝接管")
			}
			if t.setDescription == nil {
				return nil, errors.New("Network Profile 缺少所有权标记")
			}
			if err := t.setDescription(identity.ProfileGUID, expected); err != nil {
				return nil, fmt.Errorf("补写 Network Profile 所有权标记失败: %w", err)
			}
		}
	}
	return identity, nil
}

func (t *persistentNetworkProfileTracker) Cleanup(identity *networkProfileIdentity, timeout time.Duration) error {
	if identity == nil {
		return nil
	}
	if t == nil || t.listAdapters == nil || t.deleteProfile == nil {
		return errors.New("Network Profile tracker 不可用")
	}
	if isZeroGUID(identity.AdapterGUID) || isZeroGUID(identity.ProfileGUID) {
		return errors.New("Network Profile 映射中的 GUID 无效")
	}

	deadline := time.Now().Add(timeout)
	for {
		adapters, err := t.listAdapters()
		if err != nil {
			return fmt.Errorf("枚举 Windows 网卡失败: %w", err)
		}
		adapterActive := false
		profileShared := false
		for _, adapter := range adapters {
			if equalGUID(adapter.AdapterGUID, identity.AdapterGUID) {
				adapterActive = true
			}
			if equalGUID(adapter.ProfileGUID, identity.ProfileGUID) {
				profileShared = true
			}
		}
		if !adapterActive {
			if profileShared {
				return fmt.Errorf("Network Profile %s 仍被其他活动网卡使用", identity.ProfileGUID)
			}
			break
		}
		if timeout <= 0 || time.Now().After(deadline) {
			return fmt.Errorf("%w：网卡 %s 尚未移除，保留 Network Profile %s", errNetworkProfileCleanupDeferred, identity.AdapterGUID, identity.ProfileGUID)
		}
		t.sleepFor(100 * time.Millisecond)
	}

	if t.getDescription != nil {
		description, err := t.getDescription(identity.ProfileGUID)
		if err != nil {
			return fmt.Errorf("读取 Network Profile Description 失败: %w", err)
		}
		if description != networkProfileDescription(identity) {
			_ = t.removeState(identity.AdapterGUID)
			return fmt.Errorf("Network Profile %s 的 Description 标记已被修改，保留该 Profile", identity.ProfileGUID)
		}
	}
	if err := t.deleteProfile(identity.ProfileGUID); err != nil {
		return fmt.Errorf("删除 Network Profile %s 失败: %w", identity.ProfileGUID, err)
	}
	if err := t.removeState(identity.AdapterGUID); err != nil {
		return fmt.Errorf("删除 Network Profile 状态文件失败: %w", err)
	}
	return nil
}

func (t *persistentNetworkProfileTracker) Reconcile(timeout time.Duration) (NetworkProfileReconcileResult, error) {
	var result NetworkProfileReconcileResult
	if t == nil || t.listAdapters == nil || t.listDescriptions == nil || t.getDescription == nil || t.deleteProfile == nil {
		return result, errors.New("Network Profile tracker 不支持启动清理")
	}
	records, err := t.listDescriptions()
	if err != nil {
		return result, fmt.Errorf("枚举 Network Profile Description 失败: %w", err)
	}
	first, err := t.listAdapters()
	if err != nil {
		return result, fmt.Errorf("枚举 Windows 网卡失败: %w", err)
	}
	if timeout > 0 {
		delay := 500 * time.Millisecond
		if timeout < delay {
			delay = timeout
		}
		t.sleepFor(delay)
	}
	second, err := t.listAdapters()
	if err != nil {
		return result, fmt.Errorf("再次枚举 Windows 网卡失败: %w", err)
	}

	var errs []error
	for _, record := range records {
		if !strings.HasPrefix(record.Description, networkProfileDescriptionMagic) {
			continue
		}
		result.Marked++
		identity, parseErr := parseNetworkProfileDescription(record.Description)
		if parseErr != nil || !equalGUID(identity.ProfileGUID, record.ProfileGUID) {
			result.Invalid++
			continue
		}
		if networkProfileIsActive(identity, first) || networkProfileIsActive(identity, second) {
			result.Active++
			continue
		}
		current, err := t.getDescription(record.ProfileGUID)
		if err != nil {
			errs = append(errs, fmt.Errorf("读取 Network Profile %s Description 失败: %w", record.ProfileGUID, err))
			continue
		}
		if current != record.Description {
			result.Invalid++
			continue
		}
		if err := t.deleteProfile(record.ProfileGUID); err != nil {
			errs = append(errs, fmt.Errorf("删除失联 Network Profile %s 失败: %w", record.ProfileGUID, err))
			continue
		}
		if err := t.removeState(identity.AdapterGUID); err != nil {
			errs = append(errs, fmt.Errorf("删除 Network Profile 状态文件失败: %w", err))
		}
		result.Deleted++
	}
	return result, errors.Join(errs...)
}

func networkProfileDescription(identity *networkProfileIdentity) string {
	profileGUID, _ := normalizeNetworkProfileGUID(identity.ProfileGUID)
	adapterGUID, _ := normalizeNetworkProfileGUID(identity.AdapterGUID)
	interfaceName := strings.TrimSpace(identity.InterfaceName)
	markerGUID := networkProfileMarkerGUID(profileGUID, adapterGUID, interfaceName)
	encodedName := base64.RawURLEncoding.EncodeToString([]byte(interfaceName))
	return networkProfileDescriptionMagic + strings.Join([]string{markerGUID, profileGUID, adapterGUID, encodedName}, ":")
}

func parseNetworkProfileDescription(description string) (*networkProfileIdentity, error) {
	if !strings.HasPrefix(description, networkProfileDescriptionMagic) {
		return nil, errors.New("不是 wg-quick-win Network Profile 标记")
	}
	parts := strings.Split(strings.TrimPrefix(description, networkProfileDescriptionMagic), ":")
	if len(parts) != 4 {
		return nil, errors.New("Network Profile 标记字段数量无效")
	}
	markerGUID, err := normalizeNetworkProfileGUID(parts[0])
	if err != nil {
		return nil, fmt.Errorf("marker GUID 无效: %w", err)
	}
	profileGUID, err := normalizeNetworkProfileGUID(parts[1])
	if err != nil {
		return nil, fmt.Errorf("Profile GUID 无效: %w", err)
	}
	adapterGUID, err := normalizeNetworkProfileGUID(parts[2])
	if err != nil {
		return nil, fmt.Errorf("Adapter GUID 无效: %w", err)
	}
	nameBytes, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil || strings.TrimSpace(string(nameBytes)) == "" {
		return nil, errors.New("接口名无效")
	}
	interfaceName := string(nameBytes)
	if !equalGUID(markerGUID, networkProfileMarkerGUID(profileGUID, adapterGUID, interfaceName)) {
		return nil, errors.New("Network Profile 标记校验失败")
	}
	return &networkProfileIdentity{InterfaceName: interfaceName, AdapterGUID: adapterGUID, ProfileGUID: profileGUID}, nil
}

func networkProfileMarkerGUID(profileGUID, adapterGUID, interfaceName string) string {
	const namespace = "wg-quick-win/network-profile-description/v1"
	sum := sha1.Sum([]byte(namespace + "\x00" + profileGUID + "\x00" + adapterGUID + "\x00" + interfaceName))
	b := sum[:16]
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	return formatNetworkProfileGUID(b)
}

func normalizeNetworkProfileGUID(value string) (string, error) {
	compact := strings.ReplaceAll(strings.Trim(strings.TrimSpace(value), "{}"), "-", "")
	if len(compact) != 32 {
		return "", errors.New("GUID 长度无效")
	}
	b, err := hex.DecodeString(compact)
	if err != nil {
		return "", err
	}
	return formatNetworkProfileGUID(b), nil
}

func formatNetworkProfileGUID(b []byte) string {
	return strings.ToUpper(fmt.Sprintf("{%x-%x-%x-%x-%x}", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]))
}

func equalGUID(a, b string) bool {
	left, leftErr := normalizeNetworkProfileGUID(a)
	right, rightErr := normalizeNetworkProfileGUID(b)
	return leftErr == nil && rightErr == nil && left == right
}

func networkProfileIsActive(identity *networkProfileIdentity, adapters []networkAdapterIdentity) bool {
	for _, adapter := range adapters {
		if equalGUID(adapter.AdapterGUID, identity.AdapterGUID) || equalGUID(adapter.ProfileGUID, identity.ProfileGUID) {
			return true
		}
	}
	return false
}

func (t *persistentNetworkProfileTracker) save(identity *networkProfileIdentity) error {
	if identity == nil {
		return errors.New("Network Profile identity is nil")
	}
	if err := os.MkdirAll(t.stateDir, 0700); err != nil {
		return fmt.Errorf("创建 Network Profile 状态目录失败: %w", err)
	}
	data, err := json.MarshalIndent(identity, "", "  ")
	if err != nil {
		return fmt.Errorf("编码 Network Profile 状态失败: %w", err)
	}
	path := t.statePath(identity.AdapterGUID)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0600); err != nil {
		return fmt.Errorf("写入 Network Profile 状态失败: %w", err)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		_ = os.Remove(tmp)
		return fmt.Errorf("替换 Network Profile 状态失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("保存 Network Profile 状态失败: %w", err)
	}
	return nil
}

func (t *persistentNetworkProfileTracker) loadByAdapterGUID(adapterGUID string) (*networkProfileIdentity, error) {
	data, err := os.ReadFile(t.statePath(adapterGUID))
	if err != nil {
		return nil, err
	}
	var identity networkProfileIdentity
	if err := json.Unmarshal(data, &identity); err != nil {
		return nil, fmt.Errorf("解析 Network Profile 状态失败: %w", err)
	}
	if !equalGUID(identity.AdapterGUID, adapterGUID) || isZeroGUID(identity.ProfileGUID) {
		return nil, errors.New("Network Profile 状态内容无效")
	}
	return &identity, nil
}

func (t *persistentNetworkProfileTracker) statePath(adapterGUID string) string {
	name := strings.ToLower(strings.Trim(adapterGUID, "{}"))
	name = strings.ReplaceAll(name, "-", "")
	return filepath.Join(t.stateDir, name+".json")
}

func (t *persistentNetworkProfileTracker) removeState(adapterGUID string) error {
	err := os.Remove(t.statePath(adapterGUID))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (t *persistentNetworkProfileTracker) sleepFor(delay time.Duration) {
	if t.sleep != nil {
		t.sleep(delay)
		return
	}
	time.Sleep(delay)
}

func findAdapterByName(adapters []networkAdapterIdentity, interfaceName string) (networkAdapterIdentity, bool) {
	for _, adapter := range adapters {
		if strings.EqualFold(strings.TrimSpace(adapter.InterfaceName), strings.TrimSpace(interfaceName)) {
			return adapter, true
		}
	}
	return networkAdapterIdentity{}, false
}

func isZeroGUID(value string) bool {
	value = strings.TrimSpace(value)
	return value == "" || strings.EqualFold(value, "{00000000-0000-0000-0000-000000000000}")
}
