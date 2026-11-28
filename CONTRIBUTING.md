# Development

Run commands from the directory containing `go.mod`. Requires Go 1.26 or newer with the certified v1.0.0 module.

```sh
export GOFIPS140=v1.0.0
go build -tags hoba_fips -trimpath -o bin/ ./cmd/...
go vet ./...
GODEBUG=fips140=only go test -tags hoba_fips -race -count=1 ./...
```

With Go Task installed, `task build` builds all three commands and `task check` runs
all checks. Windows ARM64 tests run without the unsupported race detector.
Integration tests build and run the real CLI with temporary data.

## Code

- `cmd/hobalight-agent`, `cmd/hobalight-storage`, `cmd/hobalight-plugin-fs`: thin entry points.
- `internal/sourceplugin`: versioned Go RPC for file discovery and reads over stdio or an in-memory pipe.
- `internal/agent`: source scanning, backup, restore and query commands.
- `internal/storage`: filesystem backend, integrity, deletion and retention.
- `internal/objectapi`: opaque object protocol and transports.
- `internal/model`: shared object schema.
- `internal/config`: configuration loading and validation.
- `tests/integration`: CLI tests.
- `configs/hobalight.conf.example`: must match the generated config.

Keep these rules when changing storage:

- Objects are the source of truth. Session references can be rebuilt.
- Validate all session dependencies before GC moves objects.
- Save replaced bytes in trash. Retention starts when data enters trash.
- Protect restore paths from traversal, symlinks and overwriting different files.
- Use writer/maintenance coordination for storage changes.
- Stream large content; keep memory use bounded and allow cancellation.

See [storage design](docs/storage-backends.md) for the backend contract.

## Packages and releases

```sh
go run ./tools/package --version 1.1.0 --os linux --arch amd64
```

Output goes to `dist/`. Use `--archive-only` to build archives for other systems.
Linux installers need nFPM 2.47.0. macOS installers need `pkgbuild` and
`productbuild` on macOS. Windows MSI builds need .NET and WiX 5.0.2 on Windows.

The same workflow runs in both repositories. Work in `hoba/hoba-light`, then
copy finished changes to the root of `hoba-light`; also copy the workflow.
Keep shared files identical. The workflow starts manually and defaults to
building and testing packages. Enable `publish` on main to tag and publish
the packages after all six platform jobs pass. A retry can update a draft.
CI tests install, package replacement and removal on six platforms.

Versions use `<major>.<first-parent commit count>.0`: major `0` in `hoba`, `1` in
`hoba-light`. Binaries also show the source commit. MSI limits are 255, 255, 65535.
Keep package name `hoba-light`, macOS ID `com.hoba-soft.hobalight` and the Windows
UpgradeCode unchanged so updates replace the installed version.
