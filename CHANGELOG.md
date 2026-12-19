# Hoba Light changelog

## 1.13.0 (2026-12-19)

- Release builds now verify that all 12 packages came from the current workflow
  run. Leftover files from earlier builds no longer appear in uploads or
  checksum lists.
- Local builds now write binaries to `build/bin/` and packages to `build/dist/`.
  Update scripts that read from `bin/` or `dist/`. Installed paths stay the same.

## 1.12.0 (2026-12-15)

- `hl browse` shows abbreviated English month names alongside the numbers
  (for example, `12 Dec/` and `11 Nov/`). Date paths stay numeric.
  Quitting cancels pending file tree requests and waits for the background
  reader to stop before closing the session index.
- MCP backup progress now counts files, errors and added bytes across all
  sources in a run. The CLI still reports each source separately.
- Refactored the backup worker pool. The filesystem plugin and configuration
  parser now use a shared package for path exclusion rules.
  The agent and storage service share session path handling and progress
  formatting.

## 1.11.0 (2026-12-14)

- **Before upgrading**, check any legacy `trash_retention_days` setting.
  Use a positive integer such as `2`. Values such as `2.0` and `null` now
  fail validation. You can also move the setting to `retention.trash_days`.
  The default remains 30 days. Existing backups need no conversion.
- Backups reuse successful checks of shared data chunks within each source.
  Remote uploads restart from the beginning after an HTTP 503 response,
  even when the previous request was still reading the upload.
- In `hl browse`, loading the file tree in the background no longer prompts
  for passwords. Open a locked session in the calendar and press Tab to
  return to the tree. It retries only the locked sessions. Search reports
  skipped sessions and returns an error if all are locked. On macOS and
  Linux, the browser waits up to 60 ms for split arrow-key sequences.
- Ctrl+C now cancels `restore` and `restore-to` during planning and copying.
  Failed sessions with no files report an error. You can still recover intact
  files from partial backups.
- On filesystems that require copying into the destination, restore sets
  timestamps through the open file and checks for path replacement. A crash
  during this copy can still leave a partial file.
- `verify --repair` rechecks active objects before replacing them and skips
  file recovery when it cannot verify competing copies in the trash.
- `gc` reuses session and file metadata when planning retention and checks
  references even in expiring sessions before moving objects. It stops on
  output errors. Objects already moved or deleted stay that way.

## 1.10.0 (2026-12-14)

- Explicit backups now stop when overlapping paths have conflicting encryption
  settings. Check duplicate paths and aliases, and back up protected subdirectories
  separately. Run an interactive backup to finish setting up encryption.
- Separate keyboard input, navigation and terminal rendering in `hl browse`.
  Report output and terminal cleanup failures. Reuse unchanged rows between keys.
  New regression tests cover calendar navigation, filtering, search,
  comparison and restore. Commands, shortcuts and backup formats stay the same.

## 1.9.0 (2026-12-14)

- Browse sessions by local year, month, day and time. Open a date directly
  with `hl browse 2026/12/14` or append `/HH:MM:SS` to open a session.
- Set `retention.trash_days` alongside `days` and `sessions`. The default
  stays at 30 days. The old `trash_retention_days` setting still works.
- **Before upgrading**, move your config into the local repository and
  check relative source paths. For remote backups, set `server` to the
  HTTP(S) URL. Without it, clients use the configuration directory.
  The old `storage` field and `HOBALIGHT_STORAGE` are ignored. Replace
  `--storage` with `--config /path/to/hobalight.conf` and remove
  `transport` and `storage_binary`.
- Browse directories using one SQLite index for all sessions at
  `sessions/index.sqlite` beside the config. Backups and reads populate
  the index. Even for encrypted backups, paths and session metadata
  are visible locally. The index contains no file contents or passwords.
- New stores use the object layout without a format setting or a separate
  config. Upgrade all clients before removing old store markers. Version
  1.8 needs `store_format: 1` and earlier versions need `store.yaml`.
- GitHub Releases now show the changes for that version from this file.
- macOS packages and portable archives now target Apple Silicon only. Intel
  Mac users can still download version 1.8.0. Linux and Windows continue
  to support amd64 and arm64.
- CI tests pushes to `next` once across five platforms. Pull requests use
  those results without running a second build of the proposed merge.

## 1.8.0 (2026-12-14)

### Upgrading

- Native installers now install only `hl` (`hl.exe` on Windows). Update scripts
  and MCP launch commands that use `hobalight` or `hobalight-agent`. Use
  `hl serve` to run the storage server.
- Portable archives retain `hobalight`, the separate agent, storage server
  and filesystem plugin. They also include this changelog.
- All commands use `hobalight.conf`. Backup logs now go to `logs/` and session
  listings to `sessions/<endpoint-hash>/` beside the config. Run `hl refresh`
  to rebuild the cache. Existing backups need no conversion. Older logs
  remain in `agent-logs/` unless you move them.
- New repositories keep `store_format: 1` in `hobalight.conf` at the storage
  root. Existing `store.yaml` repositories remain readable. Upgrade all
  clients before migrating a repository to the new layout.

### Backup and browsing

- Press `d` on two directories or two files to compare them within one
  session or across sessions. The selection survives navigation. Directory
  comparisons match relative paths. File names can differ.
- Compare file versions from search results or the combined tree. Press
  `1` or `2` to preview either side and `d` to return to the diff.
- The standalone agent now accepts local storage paths as well as HTTP(S)
  URLs. New sessions and backup logs record the client name and version.
- New backup logs use local time, the executable and the command, for
  example `2026-12-14_17-43-17_hl_backup.log`. A numeric suffix prevents
  collisions when jobs start in the same second.

### MCP

- Pass `{"wait": true}` to `backup` to wait for the final status and session.
  Clients can supply a progress token to receive updates. The default call
  still returns immediately.
- Set `timeout` in seconds with `wait: true` to limit the wait. If the backup
  is still running, use the returned `run_id` with `backup_status`.

### Development

- Pushes to `next` and pull requests into `main` run tests and package
  checks on Linux, macOS and Windows for amd64 and arm64. The encryption
  tests allow more time on slower runners.
