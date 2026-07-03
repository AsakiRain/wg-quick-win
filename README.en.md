# wg-quick-win

`wg-quick-win` is a Windows service and CLI implementation of `wg-quick`. It manages WireGuard / wireguard-mix interfaces through a Windows service, with per-interface WgBin startup, DDNS endpoint refresh, enhanced DNS resolvers, and NamedPipe IPC.

中文文档: [README.md](README.md)

## Status

This repository is ready for Windows release validation. Unit tests pass with:

```powershell
go test ./...
```

## Build

```powershell
go build -o C:\path\to\installation\wg-quick-win.exe .\cmd\wg-quick-win
```

## Configuration

By default, `wg-quick-win.exe` reads files from its own directory. A typical install layout is:

```text
C:\path\to\installation\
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

For example, if the executable is `C:\opt\bin\wg-quick-win\wg-quick-win.exe` and no `--config` is provided, it reads `C:\opt\bin\wg-quick-win\config.toml`; the default interface config directory is `C:\opt\bin\wg-quick-win\interfaces`.

Select the DNS resolver with `[enhanced_dns].default_resolver`. Supported values are:

```toml
[enhanced_dns]
default_resolver = "system" # options: system, doh, dot
```

`socks5` and `http` are not resolver names and must not be used as `default_resolver`; they are transport proxies used by `doh` or `dot`.

Example files are in:

- `examples/config.toml`
- `examples/interfaces/wg0.conf`

By default, service logs are written to the configured `[log].file` path and flushed immediately for easier debugging. WgBin stdout/stderr is redirected to the same directory as `%interface%.log`; set `[log].wgbin_flush = true` only when you need immediate WgBin log flushes.

Service shutdown defaults to closing interfaces started through wg-quick-win. Set `[service].stop_interfaces_on_exit = false` to leave WgBin interfaces running when the service stops; on the next start, wg-quick-win discovers existing interfaces through `wg.exe show interfaces` for status and DDNS control.

Domain peer endpoints are resolved by wg-quick-win before configuration. Resolvers support `system`, DoT, DoH, and cache; SOCKS5/HTTP are transport proxies for DoT/DoH only, not plain DNS resolvers. `ddns-update` prints the configured endpoint, resolved IP, and whether the running endpoint was updated, unchanged, skipped, or failed.

When `default_resolver` is set to `dot` or `doh`, enabled `[enhanced_dns.socks5]` or `[enhanced_dns.http]` settings are used as the transport proxy for DoT/DoH requests. If both are enabled, SOCKS5 takes priority.

## Commands

```powershell
wg-quick-win help
wg-quick-win --allow-interactive-ipc install
wg-quick-win start-service
wg-quick-win status
wg-quick-win list
wg-quick-win up wg0
wg-quick-win sync wg0
wg-quick-win ddns-update <wg0>
wg-quick-win wg <show wg0>
wg-quick-win down wg0
wg-quick-win stop-service
wg-quick-win uninstall
```

`up`, `down`, `status`, `sync`, and `ddns-update` talk to the Windows service through `\\.\pipe\wg-quick-win`.

By default the IPC pipe is restricted to elevated Administrators and LocalSystem. If you install with `--allow-interactive-ipc`, that choice is stored in the Windows service `binPath`, not in the editable TOML config. This makes non-elevated interactive CLI use possible after an Administrator explicitly opts in during service installation.

**Verify Windows network state:**

   ```powershell
   netsh interface ipv4 show addresses
   netsh interface ipv4 show route
   netsh interface ipv4 show dnsservers
   ```
## Notes

- `only_ifaces` takes priority over `skip_ifaces`.
- The IPC pipe allows LocalSystem and Administrators and has a medium integrity label.
- `wireguard-mix.exe` requires `wintun.dll`; the launcher checks the WgBin directory and prepends the Wintun directory to the child process `PATH`.
- If direct Go UAPI control cannot access a userspace WgBin, the manager falls back to `wg.exe setconf`.
- Service installation, uninstallation, start, and stop require Administrator privileges. The CLI adds hints for common service and IPC startup errors.
