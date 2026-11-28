# Usage

Use `hobalight-agent` for backups and restores, and `hobalight-storage` for maintenance. Run `hobalight-agent --help` for all commands and options.

## Start

```sh
hobalight-agent /path/to/documents
hobalight-agent list
```

The first command backs up a directory. The second lists saved backups.

Use `hobalight-agent backup <file>` or `hobalight-agent <file>` to back up a single file.
Restoring its session places the file in the destination under its original name.

Add a session comment with `hobalight-agent backup --comment "Before upgrade" <path>`.
The short form is `hobalight-agent -c "Before upgrade" <path>`.
Comments appear in `list`; `find <text>` also matches comments.

One backup invocation creates one session. A run with multiple configured
sources records every source and its outcome in that session. Overlapping
sources share file entries, and unchanged data is reused.
Single-source sessions keep paths relative to the original directory.
Combined sessions use `root/` for Unix paths, `drive/C/` for Windows drives
and `unc/` for Windows network paths. Existing sessions keep their layout.

Run `hobalight-agent browse` for sessions from newest to oldest. Press Enter
to open a session and Tab to switch to the combined file tree. The tree fills
in as sessions load. Open a file to see its versions and press `r` to restore
the selected version.
Use `hobalight-agent ./list` for a directory named `list`; command names take priority.

Backups are not encrypted. Empty directories and file permissions are not saved.
Sessions store `completed`, `completed_with_errors`, or `failed`.
Exit codes: `0` for success, `2` when all source errors are recorded in the saved
session, `1` for storage failures or an unsaved report. Unreadable directories
are reported as a whole; their contents are unknown. For multiple sources,
failure takes priority. If storage is unavailable, even a failed session may
not be saved.

## Configuration

The config is created at `~/.hobalight/hobalight.conf` on macOS/Linux or
`%USERPROFILE%\.hobalight\hobalight.conf` on Windows. Backups go in the same folder
by default. To change this, edit the config:

```yaml
storage: /path/to/backups
directories:
  - /path/to/documents
  - path: /path/to/projects
    exclude:
      - 'node_modules/'
workers: 4
exclude:
  - '*.log'
  - 'cache/'
trash_retention_days: 30
```

`storage` also accepts an `http://` or `https://` URL implementing the object API.
Local paths use the same HTTP API over process pipes (default) or loopback TCP. Maintenance
commands (`delete`, `verify`, `gc`) need a local path on the storage host.

Relative storage and configured source paths use the config's directory.
Command paths use the working directory. Use `/` in Windows YAML paths.

Use `hobalight-agent --config /path/to/hobalight.conf <command>` for another config.
A `hobalight.conf` beside the executable also takes priority over the home config.
`hobalight-agent info` shows the config path, storage endpoint and transport.
Use `hobalight-storage info` on the storage host for repository settings,
locks and disk usage.

Settings can also be set with `HOBALIGHT_CONFIG`, `HOBALIGHT_STORAGE`,
`HOBALIGHT_DIRECTORIES`, `HOBALIGHT_WORKERS`, `HOBALIGHT_EXCLUDE` and
`HOBALIGHT_TRASH_RETENTION_DAYS`. Directory and exclusion values are YAML lists.

## Backup

```sh
hobalight-agent backup                # all configured files and directories
hobalight-agent --exclude '*.log' /path/to/documents
```

Backup reuses files with unchanged metadata. It never replaces existing objects; use `verify` to check integrity and `verify --repair` for explicit repair.
Each source can be a path or an object with `path` and `exclude`. Exclusions
on a source add to the global `exclude` and are relative to that source.
Running `backup <path>` uses the source's exclusions when the resolved path
matches a configured entry.

`--exclude` replaces global exclusions; `--exclude=` clears the global list.
Source-specific exclusions still apply.
Patterns use `/`: `*.log` matches names at any depth, `cache/` skips directories,
`/build/` selects the source root, and `**` matches directory levels.
Negation (`!`) is not supported.

## Chunking

New file objects always contain an ordered list of chunks. The default stores
one whole file per blob:

```yaml
chunking:
  mode: whole
```

For fixed-size chunks:

```yaml
chunking:
  mode: fixed
  size: 4194304
```

For content-defined boundaries, which can reuse data after insertions:

```yaml
chunking:
  mode: cdc
  min: 1048576
  average: 4194304
  max: 16777216
```

Sizes are bytes; the values above are the defaults for each mode. Fixed size must
be 1 byte to 1 GiB. CDC requires `1 <= min <= average <= max <= 1 GiB` and a
power-of-two average. Actual CDC chunk sizes depend on content. Omit settings
belonging to other modes. `HOBALIGHT_CHUNKING` accepts the same YAML mapping and
replaces the configured chunking settings.

Switching modes affects new or changed files. Unchanged files keep their existing
objects. Old `blob` metadata remains readable; no migration is needed. Restore,
view and diff read the saved references regardless of the current setting.
Use the updated agent and storage together; older binaries cannot read `chunks`.

## Find and restore

```sh
hobalight-agent list
hobalight-agent find report
hobalight-agent history /path/to/documents/report.pdf
hobalight-agent restore <session>
hobalight-agent restore <session> Documents/report.pdf
hobalight-agent restore-to <session> . /path/to/recovery
```

Use a session hash from `list`; at least eight unique characters are enough.
Use `hobalight-agent list <session>` for paths. Single-source sessions
use paths relative to their source and combined sessions use the roots shown
above.
The default restore folder is `./hobalight_restore/<short-hash>/`.
Different existing files are not overwritten.

Use `hobalight-agent view <file-hash>` to print saved content and
`hobalight-agent diff <old-session> <new-session>` to compare backups.

## Check and clean up

```sh
hobalight-storage verify
hobalight-storage verify --repair
hobalight-agent refresh
hobalight-storage delete <session>
hobalight-storage gc --dry-run
hobalight-storage gc
```

`verify` checks saved data. `--repair` looks for valid copies in storage trash. It never reads original source files. `hobalight-agent refresh` rebuilds the agent’s local session cache.

Deletion asks for confirmation and moves data to trash. `gc` collects unused
data and permanently removes trash older than `trash_retention_days` (default 30).
Use `--dry-run` to preview changes.

After a crash, a `.backup-*` file or `.gc.lock` directory may block operations.
Errors show its path. Remove it only after checking that the related process
has stopped.

Filter sessions by their creation day in local time with `--date YYYY-MM-DD` on
`list`, `find`, `history` or `browse`. For example, `hobalight-agent list --date 2026-11-07`.
File modification dates do not affect this filter. Stored timestamps and logs
stay in UTC; display and date filtering use the computer's local time zone.

Optional session retention is applied only by `gc` (also shown by `gc --dry-run`):

```yaml
retention:
  days: 30
  sessions: 10
```

For each source, keep sessions within the last 30 days **or** its 10 newest
sessions in each status: completed, completed with errors, and failed.
A combined session uses each source's own status and is kept while any
source needs it. Days mean elapsed 24-hour periods. Omit a rule or use `0`
to disable it; both disabled keeps all sessions. Removed sessions
and unused objects go to trash, subject to `trash_retention_days`. If a
reachable active blob fails its checksum, GC keeps its expired trash copies
available for `verify --repair`.

## Process transport

Keep both executables together. Local storage defaults to `transport: pipe`;
set `transport: tcp` for loopback TCP, using an available port in 49152–65535.
The equivalent environment variable is `HOBALIGHT_TRANSPORT`. For an existing
server set `storage: http://127.0.0.1:55000` (HTTPS URLs are also supported).
See [storage design](storage-backends.md) for starting a standalone server.
Agent logs are saved in `agent-logs/` beside the selected config.

Commands print results and exit. `view --mode auto|text|hex` prints file content
to stdout without reading keyboard input; use a shell pager if needed.

## MCP

Configure the MCP client to launch the agent over stdio. Use the absolute
binary and configuration paths:

```sh
/path/to/hobalight-agent --config /path/to/hobalight.conf mcp
```

The server uses the configured storage and transport. Tool output is
structured JSON. Paths refer to the machine running the agent.

| Tool | Operation |
| --- | --- |
| `backup`, `backup_status` | Start a backup and poll its run ID for progress and the resulting session ID. Omit `source` to back up every configured source in one session. |
| `list_sessions`, `list_files` | List sessions by time or files by session and optional path. |
| `find`, `file_history` | Search filenames and session comments, or list versions of a file. |
| `read_file`, `diff` | Read a file version by byte ranges or compare two versions, directories or sessions. |
| `restore` | Restore a session, directory or file to a local destination. |
| `info`, `refresh` | Inspect agent settings or rebuild its local session cache. |

Only one MCP backup runs at a time per process. Run IDs are local to that
process. Disconnecting cancels an active backup. If the session was already
published, find it with `list_sessions`. To continue reading a truncated file,
pass the returned `next_offset` as `offset` to `read_file`.
Storage maintenance commands remain in `hobalight-storage`.
