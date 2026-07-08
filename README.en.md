# wg-quick-win

`wg-quick-win` is a Windows service and CLI implementation in the spirit of `wg-quick`. It manages WireGuard / wireguard-mix interfaces through a Windows service and supports per-interface WgBin binaries, DDNS endpoint refresh, DoH/DoT resolvers, SOCKS5/HTTP transport proxies, service logs, WgBin logs, and NamedPipe IPC.

中文文档: [README.md](README.md)

## Features

- Windows service with CLI control over IPC.
- `up`, `down`, `sync`, `status`, `list`, `ddns-update`, and `wg` commands.
- Per-interface `WgBin`, supporting official WireGuard and wireguard-mix with different startup modes.
- Domain peer endpoints are resolved before interface configuration.
- Periodic DDNS updates only rewrite peer endpoints when the resolved IP changes.
- DoH / DoT resolvers, with SOCKS5 / HTTP as transport proxies for DoH/DoT.
- Immediate service log flushing by default and per-interface WgBin log files.
- Optional non-elevated interactive IPC access stored in the Windows service `binPath`, not in editable TOML.

## Fresh Install

Recommended setup order for a new Windows machine:

1. Install official WireGuard for Windows.

   Install it from the [WireGuard install page](https://www.wireguard.com/install/). It provides the official NT backend executable `wireguard.exe`, the shared control tool `wg.exe`, and the WireGuardNT system component. If an interface does not set `WgBin`, wg-quick-win uses this official NT backend.

2. Prepare the wg-quick-win directory.

   Keep the executable and config in one explicit directory:

   ```text
   C:\opt\bin\wg-quick-win\
     wg-quick-win.exe
     config.toml
     interfaces\
       wg0.conf
     logs\
   ```

   Copy the examples:

   ```powershell
   New-Item -ItemType Directory -Force C:\opt\bin\wg-quick-win\interfaces
   Copy-Item .\examples\config.toml C:\opt\bin\wg-quick-win\config.toml
   Copy-Item .\examples\interfaces\wg0.conf C:\opt\bin\wg-quick-win\interfaces\wg0.conf
   ```

3. If you only use the official NT backend, skip Wintun DLL and wireguard-mix.

   Do not set `WgBin` in the interface config. wg-quick-win will auto-detect official `wireguard.exe` and `wg.exe`, then apply WireGuard config, addresses, DNS, and routes itself.

4. If you use a userspace backend, download Wintun DLL.

   Download Wintun from [wintun.net](https://www.wintun.net/), extract the DLL matching your system architecture, usually the amd64 build. Put `wintun.dll` next to `wireguard-mix.exe`, or set the DLL path explicitly with `[wireguard].wintun` in `config.toml`. Before starting a userspace backend, wg-quick-win syncs the configured DLL into the WgBin directory because the upstream Wintun loader only searches the WgBin directory and System32.

   Note: official WireGuard may install Wintun/WireGuardNT driver components on the system, but it usually does not place a loadable `wintun.dll` in the install directory. Userspace backends need that DLL file.

5. If you use wireguard-mix, download the WgBin.

   Download `wireguard-mix.exe` from [BaiMeow/wireguard-mix](https://github.com/BaiMeow/wireguard-mix/), for example:

   ```text
   C:\opt\bin\wg-quick-win\wireguard-mix.exe
   ```

   Then set it in the interface config:

   ```ini
   [Interface]
   WgBin = C:\opt\bin\wg-quick-win\wireguard-mix.exe
   ```

   Any interface with `WgBin` is started as a userspace backend. wg-quick-win does not guess official vs modified behavior from the file name.

6. Install and start the service.

   Run as Administrator:

   ```powershell
   C:\opt\bin\wg-quick-win\wg-quick-win.exe --allow-interactive-ipc install
   C:\opt\bin\wg-quick-win\wg-quick-win.exe start-service
   ```

7. Start an interface and inspect status.

   ```powershell
   C:\opt\bin\wg-quick-win\wg-quick-win.exe list
   C:\opt\bin\wg-quick-win\wg-quick-win.exe up wg0
   C:\opt\bin\wg-quick-win\wg-quick-win.exe status
   C:\opt\bin\wg-quick-win\wg-quick-win.exe wg show
   ```

## Build

```powershell
go test ./...
go build -o C:\opt\bin\wg-quick-win\wg-quick-win.exe .\cmd\wg-quick-win
```

## Layout

By default, `wg-quick-win.exe` reads `config.toml` from its own directory. Recommended layout:

```text
C:\opt\bin\wg-quick-win\
  wg-quick-win.exe
  config.toml
  interfaces\
    wg0.conf
  logs\
```

Default paths when no `--config` is provided:

```text
config:     <exe-dir>\config.toml
interfaces: <directory-containing-config.toml>\interfaces
```

Example files:

- `examples/config.toml`
- `examples/interfaces/wg0.conf`

If you already copied the examples during the fresh install steps, you do not need to repeat this. Copy the examples:

```powershell
New-Item -ItemType Directory -Force C:\opt\bin\wg-quick-win\interfaces
Copy-Item .\examples\config.toml C:\opt\bin\wg-quick-win\config.toml
Copy-Item .\examples\interfaces\wg0.conf C:\opt\bin\wg-quick-win\interfaces\wg0.conf
```

Escape backslashes in TOML double-quoted Windows paths:

```toml
official_bin = "C:\\Program Files\\WireGuard\\wireguard.exe"
```

Or use TOML single quotes:

```toml
official_bin = 'C:\Program Files\WireGuard\wireguard.exe'
```

## Service

Run as Administrator:

```powershell
wg-quick-win --allow-interactive-ipc install
wg-quick-win start-service
```

`--allow-interactive-ipc` allows logged-in interactive users to access IPC without elevation. By default, IPC is restricted to LocalSystem and elevated Administrators.

Uninstall:

```powershell
wg-quick-win stop-service
wg-quick-win uninstall
```

If Windows returns `1072`, the service is marked for deletion but still has open handles. Close Services, Event Viewer, and old terminals, then wait; reboot Windows if needed.

## WireGuard Backends

`wg-quick-win` supports two backend types:

- Official NT backend: used when an interface does not set `WgBin`. wg-quick-win calls the official WireGuard for Windows `wireguard.exe /installtunnelservice` to create the WireGuardNT interface, then applies runtime config and configures addresses, DNS, and routes itself.
- Userspace backend: used when an interface sets `WgBin`. The binary name does not matter; wg-quick-win starts it as a userspace process and injects Wintun using `[wireguard].wintun` or auto-detection.

Global WireGuard path settings:

```toml
[wireguard]
official_bin = ""
wg_tool = ""
wintun = ""
```

`official_bin`, `wg_tool`, and `wintun` are optional:

- Auto-detection is used only when a value is empty or omitted. If a path is explicitly configured, wg-quick-win uses exactly that path and fails early if it does not exist.
- If `official_bin` is empty, wg-quick-win auto-detects the official WireGuard for Windows `wireguard.exe` from `C:\Program Files\WireGuard`, `C:\Program Files (x86)\WireGuard`, or `PATH`.
- If `wg_tool` is empty, wg-quick-win auto-detects `wg.exe` for the `wg` command, status checks, and userspace `setconf` fallback.
- `wintun` may point to either `wintun.dll` or the directory containing it. If empty, userspace backends search the WgBin directory, `PATH`, the official WireGuard directories, and `System32`. Once found, the DLL is synced into the WgBin directory so the Wintun loader can find it.
- The official `wireguard.exe` backend uses WireGuard for Windows tunnel services and does not need wg-quick-win to inject a Wintun path.
- Install official WireGuard for Windows first if you rely on auto-detection; it provides `wireguard.exe`, `wg.exe`, and the system components required by the official NT backend.
- If you use a userspace backend, also prepare `wintun.dll` from [wintun.net](https://www.wintun.net/). The official WireGuard install directory usually does not contain this DLL.
- `default_bin` is deprecated and ignored. Userspace backends must set `WgBin` in the interface config.

Userspace backend example:

```ini
[Interface]
WgBin = C:\opt\bin\wg-quick-win\wireguard-mix.exe
```

## DNS And DDNS

Select the DNS resolver with `[enhanced_dns].default_resolver`:

```toml
[enhanced_dns]
default_resolver = "system" # options: system, doh, dot
```

`socks5` and `http` are not resolver names and must not be used as `default_resolver`. They are transport proxies used by `doh` or `dot`; SOCKS5 takes priority if both are enabled.

For endpoint resolution, DoH / DoT query A records first. If no usable IPv4 result is available, they query AAAA records, so IPv6-only endpoints can still be written into the WireGuard runtime config.

`ddns-update` prints:

```text
wg0  endpoint=example.com:51820  previous_ip=1.2.3.4  resolved_ip=1.2.3.4  status=unchanged
```

Statuses:

- `updated`: resolved IP differs from the current endpoint and was updated.
- `unchanged`: resolved IP did not change, so the endpoint was not rewritten.
- `skipped: interface not running`: the interface is not running.
- `error: ...`: resolve or update failed.

## Commands

```powershell
wg-quick-win help
wg-quick-win list
wg-quick-win status
wg-quick-win status wg0
wg-quick-win up wg0
wg-quick-win sync wg0
wg-quick-win ddns-update
wg-quick-win ddns-update wg0
wg-quick-win wg show
wg-quick-win wg show wg0
wg-quick-win down wg0
```

`up`, `down`, `sync`, `ddns-update`, and `wg` stream service-side progress to the CLI, making WgBin startup, UAPI, `wg.exe setconf`, and network configuration failures easier to diagnose.

## Logs

Service logs are configured by `[log].file`. The example config writes to:

```text
C:\opt\bin\wg-quick-win\logs\service.log
```

Each interface's WgBin stdout/stderr is written to:

```text
C:\opt\bin\wg-quick-win\logs\<interface>.log
```

`[log].flush = true` flushes service logs immediately. `[log].wgbin_flush = true` also flushes WgBin logs immediately, which is mainly useful when debugging wireguard-mix.

## Notes

- `only_ifaces` takes priority over `skip_ifaces`.
- `[start_on_boot].only_ifaces` only controls boot startup; `[ddns].only_ifaces` only controls DDNS monitoring. They do not affect each other.
- If `[start_on_boot].enabled = true` and `[start_on_boot].only_ifaces = []`, all configured interfaces not excluded by `skip_ifaces` will be started.
- `[service].stop_interfaces_on_exit = true` stops interfaces when the service stops; set it to `false` to leave interfaces running.
- Explicit `official_bin`, `wg_tool`, and `wintun` paths never fall back to auto-detection. Remove the setting or set it to an empty string to auto-detect.
- Userspace WgBin backends require `wintun.dll`; the launcher checks WgBin dependencies and syncs the configured Wintun DLL into the WgBin directory. Download the DLL from [wintun.net](https://www.wintun.net/).
- The official NT backend does not need a separate Wintun setting. If official WireGuard is installed in the default directory, `official_bin` can be left empty too.
- `default_bin` is deprecated, still parsed, but no longer affects backend selection.
- If Go UAPI cannot access a userspace WgBin, the manager falls back to `wg.exe setconf`.
- Service install, uninstall, start, and stop require Administrator privileges. The CLI adds hints for 1053, 1058, 1072, access denied, and missing IPC pipe errors.

## Troubleshooting

Inspect Windows network state:

```powershell
netsh interface ipv4 show addresses
netsh interface ipv4 show route
netsh interface ipv4 show dnsservers
```

Inspect WireGuard state:

```powershell
wg-quick-win wg show
```

If `start-service` reports `1058`, the service may be disabled. Repair it with:

```powershell
wg-quick-win --allow-interactive-ipc install
wg-quick-win start-service
```
