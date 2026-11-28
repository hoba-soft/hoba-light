# Install

Download a package from this repository's Releases.
Choose `amd64` for Intel/AMD or `arm64` for ARM, including Apple Silicon.
Checksums are in `SHA256SUMS`. Packages are unsigned; macOS packages are not notarized.

## Upgrade from a single executable

Packages include `hobalight`, a single executable for backup, restore and
storage maintenance. It runs local storage in the same process and
communicates over an in-memory pipe. Use `hobalight storage-info` for storage settings.
The `backup --force` option has been removed.

The separate `hobalight-agent` and `hobalight-storage` commands are also available.
Keep `hobalight-plugin-fs` beside `hobalight-agent` for backups.
The combined `hobalight` binary includes the filesystem plugin.

Current versions read older sessions. Before downgrading, check the target
version's support for combined sessions and chunked file metadata. Releases
from before those formats may be unable to read newly created sessions.

## macOS

### Homebrew

```sh
brew install hoba-soft/tap/hoba-light
brew upgrade hoba-soft/tap/hoba-light
```

Homebrew also installs `hl` as a shortcut for `hobalight`.

### Release package

Open the `.pkg` file. Install a newer package the same way to update.
Commands are installed in `/usr/local/bin`.

To uninstall:

```sh
sudo rm /usr/local/bin/hobalight /usr/local/bin/hobalight-agent /usr/local/bin/hobalight-storage /usr/local/bin/hobalight-plugin-fs
sudo rm -rf /usr/local/share/doc/hobalight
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

Open the `.msi` file, then open a new terminal to use `hobalight`.
Commands are installed in `%ProgramFiles%\hobalight` and added to PATH.
Install a newer MSI to update. Uninstall through Windows Settings.

## Archives

Extract the `.tar.gz` or `.zip`. The `hobalight` executable can run on its own.
For a separately running server, configure `hobalight` or `hobalight-agent` with its HTTP(S) URL.
Update by replacing the executables.

Configuration and backups stay in your home directory by default.
Updating or uninstalling leaves them in place.
See [configuration](usage.md#configuration) to change their location.
