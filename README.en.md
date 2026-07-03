# wg-quick-win

`wg-quick-win` is a Windows service and CLI implementation in the spirit of `wg-quick`. It manages WireGuard / wireguard-mix interfaces through a Windows service and supports per-interface WgBin binaries, DDNS endpoint refresh, DoH/DoT resolvers, SOCKS5/HTTP transport proxies, service logs, WgBin logs, and NamedPipe IPC.

中文文档: [README.md](README.md)

## Features

- Windows service with CLI control over IPC.
- `up`, `down`, `sync`, `status`, `list`, `ddns-update`, and `wg` commands.
- Per-interface `WgBin`, supporting official WireGuard and wireguard-mix.
- Domain peer endpoints are resolved before interface configuration.
- Periodic DDNS updates only rewrite peer endpoints when the resolved IP changes.
- DoH / DoT resolvers, with SOCKS5 / HTTP as transport proxies for DoH/DoT.
- Immediate service log flushing by default and per-interface WgBin log files.
- Optional non-elevated interactive IPC access stored in the Windows service `binPath`, not in editable TOML.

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

Copy the examples:

```powershell
New-Item -ItemType Directory -Force C:\opt\bin\wg-quick-win\interfaces
Copy-Item .\examples\config.toml C:\opt\bin\wg-quick-win\config.toml
Copy-Item .\examples\interfaces\wg0.conf C:\opt\bin\wg-quick-win\interfaces\wg0.conf
```

Escape backslashes in TOML double-quoted Windows paths:

```toml
default_bin = "C:\\Program Files\\WireGuard\\wireguard.exe"
```

Or use TOML single quotes:

```toml
default_bin = 'C:\Program Files\WireGuard\wireguard.exe'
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

## DNS And DDNS

Select the DNS resolver with `[enhanced_dns].default_resolver`:

```toml
[enhanced_dns]
default_resolver = "system" # options: system, doh, dot
```

`socks5` and `http` are not resolver names and must not be used as `default_resolver`. They are transport proxies used by `doh` or `dot`; SOCKS5 takes priority if both are enabled.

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
- `[service].stop_interfaces_on_exit = true` stops interfaces when the service stops; set it to `false` to leave interfaces running.
- `wireguard-mix.exe` requires `wintun.dll`; the launcher checks the WgBin directory and prepends the Wintun directory to the child process `PATH`.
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
