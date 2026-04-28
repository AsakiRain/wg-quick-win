package daemon

import (
	"fmt"
	"time"

	"github.com/wg-quick-win/wg-quick-win/wgconfig"
)

// InterfaceStarter 抽象接口启动器，便于测试。
type InterfaceStarter interface {
	StartInterface(cfg *wgconfig.InterfaceConfig) error
}

// StartOnBoot 扫描配置目录并按规则启动接口。
func StartOnBoot(cfg *wgconfig.GlobalConfig, starter InterfaceStarter) error {
	if cfg == nil {
		return fmt.Errorf("global config is nil")
	}
	if starter == nil {
		return fmt.Errorf("starter is nil")
	}
	if !cfg.StartOnBoot.Enabled {
		return nil
	}

	ifaces, err := wgconfig.ScanInterfaceConfigs(cfg.StartOnBoot.ConfigDir)
	if err != nil {
		return err
	}

	for name, icfg := range ifaces {
		if !cfg.StartOnBoot.ShouldStartOnBoot(name) {
			continue
		}
		icfg.Name = name

		if err := startWithRetry(starter, icfg, 3, 200*time.Millisecond); err != nil {
			// 单接口失败不影响其他接口
			continue
		}
	}

	return nil
}

func startWithRetry(starter InterfaceStarter, cfg *wgconfig.InterfaceConfig, maxRetry int, interval time.Duration) error {
	if maxRetry <= 0 {
		maxRetry = 1
	}
	var lastErr error
	for i := 0; i < maxRetry; i++ {
		if err := starter.StartInterface(cfg); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i < maxRetry-1 {
			time.Sleep(interval)
		}
	}
	return lastErr
}
