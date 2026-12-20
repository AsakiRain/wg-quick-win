# wg-quick-win

`wg-quick-win` is a Windows service and CLI tool in the spirit of `wg-quick`. It manages WireGuard / wireguard-mix interfaces through a Windows service, with support for per-interface WgBin binaries, domain endpoint DDNS refresh, DoH/DoT resolution, SOCKS5/HTTP transport proxies, service logs, WgBin logs, and NamedPipe IPC.

中文文档: [README.md](README.md)

## Features

- Windows service hosting, with CLI control over IPC.
- Supports common commands: `up` / `down` / `sync` / `status` / `list` / `ddns-update` / `wg`.
- Supports custom `WgBin` per interface. Official WireGuard and wireguard-mix use different backend startup modes.
- Supports DoH / DoT DNS resolvers, with SOCKS5 / HTTP as transport proxies for DoH/DoT.
- Supports DDNS.
- Supports starting interfaces on boot.

## Commands

```powershell
wg-quick-win.exe help
wg-quick-win.exe version
wg-quick-win.exe list
wg-quick-win.exe status
wg-quick-win.exe status wg0
wg-quick-win.exe up wg0
wg-quick-win.exe sync wg0
wg-quick-win.exe ddns-update
wg-quick-win.exe ddns-update wg0
wg-quick-win.exe wg show
wg-quick-win.exe wg show wg0
wg-quick-win.exe down wg0
```

`up`, `down`, `sync`, `ddns-update`, and `wg` stream service-side progress to the CLI, which helps diagnose WgBin startup, UAPI, `wg.exe setconf`, and network configuration errors.

## Fresh Install

1. **Install official WireGuard for Windows.**

   Install it from the [WireGuard install page](https://www.wireguard.com/install/).

   It provides the official NT backend executable `wireguard.exe`, the shared control tool `wg.exe`, and the WireGuardNT system component. When an interface config does not set `WgBin`, wg-quick-win uses this official NT backend.

2. **Prepare the wg-quick-win directory.**

   Keep the executable and configuration in one explicit directory:

   ```text
   C:\opt\bin\wg-quick-win\
     wg-quick-win.exe
     config.toml
     interfaces\
       wg0.conf
     logs\
   ```

   Copy the example configuration:

   ```powershell
   New-Item -ItemType Directory -Force C:\opt\bin\wg-quick-win\interfaces
   Copy-Item .\examples\config.toml C:\opt\bin\wg-quick-win\config.toml
   Copy-Item .\examples\interfaces\wg0.conf C:\opt\bin\wg-quick-win\interfaces\wg0.conf
   ```

3. **If you only use the official NT backend, you can skip Wintun DLL and wireguard-mix.**

   In this mode, do **not** set `WgBin` in the interface config. wg-quick-win auto-detects official `wireguard.exe`, starts the interface, then uses official `wg.exe` to apply WireGuard config, addresses, DNS, and routes.

4. **If you use a userspace backend, download Wintun DLL.**

   - Download Wintun from [wintun.net](https://www.wintun.net/).

   - Extract the `wintun.dll` matching your system architecture, usually the amd64 build.
     You can place `wintun.dll` next to the WireGuard userspace program, or explicitly set the DLL path with `[wireguard].wintun` in `config.toml`.

   - Before starting a userspace backend, wg-quick-win syncs the DLL into the WgBin directory to avoid load failures, because userspace backends only search the application directory and `System32`.

   > Note: official WireGuard may install Wintun/WireGuardNT driver components on the system, but it usually does not place a loadable `wintun.dll` in the install directory. Userspace backends need this DLL file.

5. **If you use wireguard-mix, download the WgBin.**

   Download `wireguard-mix.exe` from [BaiMeow/wireguard-mix](https://github.com/BaiMeow/wireguard-mix/), for example:

   ```text
   C:\opt\bin\wg-quick-win\wireguard-mix.exe
   ```

   Then set it in the matching interface config:

   ```ini
   [Interface]
   WgBin = C:\opt\bin\wg-quick-win\wireguard-mix.exe
   ```

   Any interface with a custom `WgBin` is started as a userspace backend with Wintun.

6. **Install and start the service.**

   Run as Administrator:

   ```powershell
   .\wg-quick-win.exe install
   .\wg-quick-win.exe start-service
   ```

   The program registers the path of the currently running `wg-quick-win.exe` with the Windows service. After installation, do **not** delete or move that file.

   Optional install flags:

   - `--allow-interactive-ipc` allows logged-in users to access IPC without elevation, convenient for personal use.
   - `--no-allow-interactive-ipc` restricts service IPC to `Administrators` and `LocalSystem`.
   - `--config` specifies the config file path. The service will read that file every time it starts.

7. **Start an interface and inspect status.**

   ```powershell
   .\wg-quick-win.exe list
   .\wg-quick-win.exe up wg0
   .\wg-quick-win.exe status
   .\wg-quick-win.exe wg show
   ```

8. **Optionally add the program directory to Path for easier use.**

## Uninstall

```powershell
.\wg-quick-win.exe stop-service
.\wg-quick-win.exe uninstall
```

**Note: if the config loaded by the service at startup has `stop_interfaces_on_exit = false`, stopping the service will not actively stop interfaces, and interfaces or userspace processes may remain after uninstall. To clean up completely, run `.\wg-quick-win.exe down <interface>` before uninstalling the service.**

## Build

```powershell
.\scripts\build.ps1
```

The default output is `bin\wg-quick-win.exe`, with version, commit, and build time injected automatically. Release build example:

```powershell
.\scripts\build.ps1 -Version 2.0.1 -Package
```

The package is written to `bin\wg-quick-win-<version>-windows-amd64.zip`.

## Windows Network Profile Cleanup

When a typical userspace WireGuard program recreates an adapter through Wintun, Windows may assign a new Adapter GUID and retain historical Network Profiles such as `wg0 2` or `wg0 3`. To prevent these records from accumulating, wg-quick-win marks managed userspace Profiles with a `Description` beginning with `DO_NOT_EDIT:WG_QUICK_WIN_NETPROFILE:`.

After an interface closes, wg-quick-win deletes only the exact Profile GUID and linked Signatures when the Adapter is gone and the marker still matches. It never deletes active interfaces, official NT Profiles, unmarked Profiles, or Profiles whose `Description` was edited by the user; editing the marker opts that Profile out of automatic cleanup. If Adapter removal is slow, startup and background checks finish the cleanup later.

With `stop_interfaces_on_exit = false`, the service does not stop or clean interfaces for an ordinary stop, service restart, or Windows shutdown. On its next start, it re-adopts a live userspace interface by matching the interface name reported by `wg.exe` with a config that explicitly sets `WgBin`. It does not verify the process path or restart the process. If an interface disappeared or was recreated while the service was stopped, the old Profile is cleaned and the replacement is marked. Run `wg-quick-win.exe sync <interface>` if the external restart did not restore the full network configuration.

## Configuration

### WireGuard Backends

`wg-quick-win` supports two backend types:

- Official NT backend: used when an interface config does not set `WgBin`. wg-quick-win calls official WireGuard for Windows `wireguard.exe /installtunnelservice` to create a WireGuardNT interface, then applies runtime config and configures addresses, DNS, and routes itself.
- Userspace backend: used when an interface config sets `WgBin`. The binary name does not matter; it is started as a userspace program, and Wintun is injected using `[wireguard].wintun` or auto-detection.

Global WireGuard path settings:

```toml
[wireguard]
official_bin = ""
wg_tool = ""
wintun = ""
```

`official_bin`, `wg_tool`, and `wintun` are optional:

- **Auto-detection is used only when the value is empty or omitted. If a path is explicitly set, wg-quick-win uses exactly that path.** If the configured path does not exist, startup fails immediately and does not fall back to auto-detection.
- If `official_bin` is empty, wg-quick-win auto-detects official WireGuard for Windows `wireguard.exe` from `C:\Program Files\WireGuard`, `C:\Program Files (x86)\WireGuard`, or `PATH`.
- If `wg_tool` is empty, wg-quick-win auto-detects `wg.exe` for the `wg` subcommand, status queries, and userspace backend `setconf` fallback.
- `wintun` may point to a `wintun.dll` file or the directory containing it. If empty, userspace backends search the WgBin directory, `PATH`, official WireGuard directories, and `System32`. Once found, the DLL is synced into the WgBin directory so the Wintun loader can find it.
- **If you rely on auto-detection, install official WireGuard for Windows first. It provides `wireguard.exe`, `wg.exe`, and the system components required by the official NT backend.**
- **If you use a userspace backend, also prepare `wintun.dll` from [wintun.net](https://www.wintun.net/). The official WireGuard install directory usually does not contain this DLL.**
- **`default_bin` is deprecated and ignored. Userspace backends must explicitly set `WgBin` in the interface config.**

Userspace backend example:

```ini
[Interface]
WgBin = C:\opt\bin\wg-quick-win\wireguard-mix.exe
```

Interface configs support common WireGuard / wg-quick fields:

```ini
[Interface]
PrivateKey = ...
ListenPort = 51820
FwMark = 0
Address = 10.0.0.2/24
DNS = 1.1.1.1
MTU = 1420
Table = auto
PreUp = ...
PostUp = ...
PreDown = ...
PostDown = ...

[Peer]
PublicKey = ...
PresharedKey = ...
Endpoint = example.com:51820
AllowedIPs = 0.0.0.0/0
PersistentKeepalive = 25
```

`SaveConfig` is not supported; wg-quick-win does not write interface config files back to disk. Unknown interface config options fail fast instead of being silently ignored.

`FwMark` is mainly a WireGuard field for Linux / BSD policy routing or firewall rules. Windows has no equivalent semantics. wg-quick-win parses and passes it through for config compatibility, but it usually has no practical effect on Windows; omitting `FwMark` means the field is not sent, while `FwMark = 0` or `FwMark = off` explicitly clears the mark.

### DNS And DDNS

Select the DNS resolver with `[enhanced_dns].default_resolver`:

```toml
[enhanced_dns]
default_resolver = "system" # options: system, doh, dot

[enhanced_dns.cache]
enabled = true
cache_negative = false
ttl_s = 300
negative_ttl_s = 60
```

Time settings in `config.toml` use integer seconds and the `_s` suffix. Boot and DDNS checks use `interval_s`, the DDNS handshake threshold uses `handshake_max_s`, and proxies, DoH and DoT use `timeout_s`. **Rename legacy time keys before upgrading. Old keys are ignored and defaults apply.** WireGuard interface files retain the standard `PersistentKeepalive` field in seconds.

Successful lookups use the local `ttl_s` regardless of upstream TTL. The old `default_ttl` maps to `ttl_s`. The resolver ignores `min_ttl` and `max_ttl`. Only when `cache_negative` is enabled are NXDOMAIN and NODATA cached for `negative_ttl_s` seconds. EOF, timeouts and SERVFAIL always allow a retry on the next lookup.

`socks5` and `http` are not resolver names and must not be used as `default_resolver`. They are transport proxies used only when `default_resolver = "doh"` or `"dot"`; SOCKS5 takes priority if both are enabled.

For endpoint resolution, DoH / DoT query A records first. If no usable IPv4 result is available, they query AAAA records.

`ddns-update` prints:

```text
wg0  endpoint=example.com:51820  previous_ip=1.2.3.4  resolved_ip=1.2.3.4  status=unchanged
```

Statuses:

- `updated`: the resolved IP differs from the current endpoint and was updated.
- `unchanged`: the resolved IP did not change, so the endpoint was not rewritten.
- `skipped: interface not running`: the interface is not running, so it is not updated.
- `error: ...`: resolve or update failed.

### Logs

Service logs are configured by `[log].file`. The example config writes to:

```text
C:\opt\bin\wg-quick-win\logs\service.log
```

Each interface's WgBin stdout/stderr is written to the same directory by default:

```text
C:\opt\bin\wg-quick-win\logs\<interface>.log
```

- `[log].flush = true` flushes service logs immediately.

- `[log].wgbin_flush = true` also flushes WgBin logs immediately, which is mainly useful when debugging wireguard-mix.

### Notes

- **`only_ifaces` takes priority over `skip_ifaces`.**
- When `[start_on_boot].enabled = true`, the service checks target interfaces every `[start_on_boot].interval_s` seconds. If an interface is not running or was stopped externally, the service tries to start it again; already running interfaces are skipped. A successful `wg-quick-win down <interface>` suppresses this automatic restart until an explicit `up`/`sync` or a service restart.
- `[start_on_boot].only_ifaces` only controls automatic startup/keepalive; `[ddns].only_ifaces` only controls DDNS monitoring. They do not affect each other.
- DDNS monitoring runs on a separate timer per interface. For the same interface, `up`, `sync`, `down`, automatic keepalive, and DDNS updates are serialized so they do not modify runtime config at the same time.
- With `[service].stop_interfaces_on_exit = true`, an ordinary stop, service restart, or Windows shutdown attempts to close interfaces. With `false`, no service stop signal actively closes or cleans interfaces; that work is deferred until the next service start. The value is read when the service starts, so restart the service after changing it.

## Troubleshooting

- If Go UAPI cannot access a userspace WgBin, the manager falls back to `wg.exe setconf`.
- Service install, uninstall, start, and stop require Administrator privileges. The CLI adds hints for 1053, 1058, 1072, access denied, and missing IPC pipe errors.

- **If Windows returns `1072`**, the service is marked for deletion but still has open handles. Close Services, Event Viewer, and old terminals, then wait; reboot Windows if needed.

Inspect Windows network state:

```powershell
netsh interface ipv4 show addresses
netsh interface ipv4 show route
netsh interface ipv4 show dnsservers
```

Inspect WireGuard state:

```powershell
.\wg-quick-win.exe wg show
```

If `start-service` reports `1058`, the service may be disabled. Repair it with:

```powershell
.\wg-quick-win.exe install
.\wg-quick-win.exe start-service
```

Inspect service installation:

```cmd
sc.exe qc wg-quick-win
```
