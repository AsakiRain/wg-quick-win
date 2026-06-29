# wg-quick-win

Windows service + CLI implementation of `wg-quick` with per-interface WgBin, DDNS endpoint refresh, enhanced DNS resolvers, and NamedPipe IPC.

## Status

This repository is ready for Windows release validation. Unit tests pass with:

```powershell
go test ./...
```

## Build

```powershell
go build -o C:\opt\bin\wg-quick-win\wg-quick-win.exe .\cmd\wg-quick-win
```

## Configuration

By default, `wg-quick-win.exe` reads files from its own directory. A typical install layout is:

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
interfaces: <config-dir>\interfaces
```

Example files are in:

- `examples/config.toml`
- `examples/interfaces/wg0.conf`

By default, service logs are written to the configured `[log].file` path and flushed immediately for easier debugging. WgBin stdout/stderr is redirected to the same directory as `%interface%.log`; set `[log].wgbin_flush = true` only when you need immediate WgBin log flushes.

Service shutdown defaults to closing interfaces started through wg-quick-win. Set `[service].stop_interfaces_on_exit = false` to leave WgBin interfaces running when the service stops; on the next start, wg-quick-win discovers existing interfaces through `wg.exe show interfaces` for status and DDNS control.

Domain peer endpoints are resolved by wg-quick-win before configuration, using the configured resolver stack (`system`, SOCKS5, HTTP proxy, DoT, DoH, and cache). `ddns-update` prints the configured endpoint, resolved IP, and whether the running endpoint was updated, unchanged, skipped, or failed.

## Commands

```powershell
wg-quick-win help
wg-quick-win --allow-interactive-ipc install
wg-quick-win start-service
wg-quick-win status
wg-quick-win list
wg-quick-win up wg0
wg-quick-win sync wg0
wg-quick-win ddns-update wg0
wg-quick-win wg show wg0
wg-quick-win down wg0
wg-quick-win stop-service
wg-quick-win uninstall
```

`up`, `down`, `status`, `sync`, and `ddns-update` talk to the Windows service through `\\.\pipe\wg-quick-win`.

By default the IPC pipe is restricted to elevated Administrators and LocalSystem. If you install with `--allow-interactive-ipc`, that choice is stored in the Windows service `binPath`, not in the editable TOML config. This makes non-elevated interactive CLI use possible after an Administrator explicitly opts in during service installation.

## Integration Test Checklist

1. Build and copy the binary:

   ```powershell
   New-Item -ItemType Directory -Force C:\opt\bin\wg-quick-win\interfaces
   go build -o C:\opt\bin\wg-quick-win\wg-quick-win.exe .\cmd\wg-quick-win
   ```

2. Copy or adapt the example config:

   ```powershell
   Copy-Item .\examples\config.toml C:\opt\bin\wg-quick-win\config.toml
   Copy-Item .\examples\interfaces\wg0.conf C:\opt\bin\wg-quick-win\interfaces\wg0.conf
   ```

3. Edit `wg0.conf` with real keys, endpoint, `AllowedIPs`, and `WgBin`.

4. Run PowerShell as Administrator and install the service:

   ```powershell
   C:\opt\bin\wg-quick-win\wg-quick-win.exe --allow-interactive-ipc install
   C:\opt\bin\wg-quick-win\wg-quick-win.exe start-service
   ```

5. Start and inspect an interface:

   ```powershell
   C:\opt\bin\wg-quick-win\wg-quick-win.exe up wg0
   C:\opt\bin\wg-quick-win\wg-quick-win.exe status wg0
   C:\opt\bin\wg-quick-win\wg-quick-win.exe ddns-update wg0
   ```

6. Verify Windows network state:

   ```powershell
   netsh interface ipv4 show addresses
   netsh interface ipv4 show route
   netsh interface ipv4 show dnsservers
   ```

7. Stop and uninstall:

   ```powershell
   C:\opt\bin\wg-quick-win\wg-quick-win.exe down wg0
   C:\opt\bin\wg-quick-win\wg-quick-win.exe stop-service
   C:\opt\bin\wg-quick-win\wg-quick-win.exe uninstall
   ```

## Notes

- `only_ifaces` takes priority over `skip_ifaces`.
- Interface-level `SkipDDNS` is intentionally not supported; DDNS filtering is configured globally.
- The IPC pipe allows LocalSystem and Administrators and has a medium integrity label.
- `wireguard-mix.exe` requires `wintun.dll`; the launcher checks the WgBin directory and prepends the Wintun directory to the child process `PATH`.
- If direct Go UAPI control cannot access a userspace WgBin, the manager falls back to `wg.exe setconf`.
- Service installation, uninstallation, start, and stop require Administrator privileges. The CLI adds hints for common service and IPC startup errors.
