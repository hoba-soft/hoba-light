# Install

Download a package from this repository's Releases.
For Linux and Windows, choose `amd64` for Intel/AMD or `arm64` for ARM.
macOS packages require Apple Silicon. Version 1.8.0 was the last release for Intel Macs.
Checksums are in `SHA256SUMS`. Packages are unsigned; macOS packages are not notarized.

Installers provide one executable, `hl` (`hl.exe` on Windows). Run `hl --help`
for commands, including `hl serve` for the HTTP storage server. Update scripts
that invoke `hobalight` to use `hl`.

Current versions read older sessions. Before downgrading, check the target
version's support for combined sessions and chunked file metadata. Releases
from before those formats may be unable to read newly created sessions.

## macOS

### Homebrew

```sh
brew install hoba-soft/tap/hoba-light
brew upgrade hoba-soft/tap/hoba-light
```

Run `hl --version` to check the installed version.

### Release package

Open the `.pkg` file. Install a newer package the same way to update.
The package installs `/usr/local/bin/hl`.

To uninstall:

```sh
sudo rm /usr/local/bin/hl
sudo pkgutil --forget com.hoba-soft.hobalight
```

## Linux

Replace `VERSION` with the release version.

Debian / Ubuntu:

```sh
sudo apt install ./hobalight_VERSION_linux_amd64.deb
```

Remove with `sudo apt remove hoba-light`.

Fedora:

```sh
sudo dnf install ./hobalight_VERSION_linux_amd64.rpm
```

Update with `sudo dnf upgrade ./<package>.rpm`.
Remove with `sudo dnf remove hoba-light`.

## Windows

Open the `.msi` file, then open a new terminal to use `hl`.
The installer adds `%ProgramFiles%\hobalight` to PATH.
Install a newer MSI to update. Uninstall through Windows Settings.

## Archives

Extract the `.tar.gz` or `.zip`. Use `hobalight` in place of `hl` in examples.
It runs on its own. The archive also includes documentation and three
component binaries. Keep `hobalight-plugin-fs` beside `hobalight-agent`
when testing the separate agent. Start the server with `hobalight serve`
or `hobalight-storage serve`.
For a separately running server, configure `hobalight` or `hobalight-agent` with its HTTP(S) URL.
Update by replacing the executables.

Configuration and backups stay in your home directory by default.
Updating or uninstalling leaves them in place.
See [configuration](usage.md#configuration) to change their location.
