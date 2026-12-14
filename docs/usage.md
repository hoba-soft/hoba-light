# Usage

Use `hl` for backups, restores and local maintenance. Run `hl --help` for commands and options.

## Start

```sh
hl /path/to/documents
hl list
```

The first command backs up a directory. The second lists saved backups.

Use `hl backup <file>` or `hl <file>` to back up a single file.
Restoring its session places the file in the destination under its original name.

Add a session comment with `hl backup --comment "Before upgrade" <path>`.
The short form is `hl -c "Before upgrade" <path>`.
Comments appear in `list`; `find <text>` also matches comments.

One backup invocation creates one session. A run with multiple configured
sources records every source and its outcome in that session. Overlapping
sources share file entries, and unchanged data is reused.
Single-source sessions keep paths relative to the original directory.
Combined sessions use `root/` for Unix paths, `drive/C/` for Windows drives
and `unc/` for Windows network paths. Existing sessions keep their layout.

Run `hl browse` to explore sessions by local year, month, day and time,
newest first. The browser skips shared levels on startup. Press Left to
go up a level. Start at any level with `hl browse 2026/12/14` or open a
unique session with `hl browse 2026/12/14/18:16:01`. If multiple sessions
share a second, open the day and choose by hash. Press Enter
to open a group or session and Tab to switch to the combined file tree. The tree fills
in as sessions load. In a session, select a file. In the combined tree, open
a file and select a version. Press Enter to preview it, `r` to restore it,
or `o` to restore it and open it in the default application.
The preview loads data as you scroll. Binary files open in hex. Press `x`
for hex or `t` for text.
To compare sessions, press `d` on the base session, then `d` on a second
session. Inside a session, press `d` on a directory or file, navigate to
another item of the same kind and press `d` again. Use Left to return to the
session list and open another session without losing the selection. Directory
comparisons match paths relative to each selected directory. Files can have
different names. You can also select file versions from search results or
the combined tree. Press Esc or `d` on the base again to clear it.

The comparison tree shows changed paths: `+` added, `-` removed, `~` modified (including
metadata). Directory markers summarize changes below them; unchanged files
are omitted. Enter opens directories or a file diff. In a file, use `1` for
before, `2` for after, `d` for diff, and `t`/`x` for text/hex. An absent side
is shown explicitly. Restore with `r`, or restore and open with `o`: in the
tree this uses the after version (before for removed files); in a content
preview it uses the displayed version. The footer names the restored side.
Left goes back. Comparisons follow the same path matching rules as `diff`.
In the combined file tree, open a file's version list and press `d` on a base
version, then `d` on another version to compare them. The same before/after,
text/hex and restore controls apply. Pressing `d` on the base clears it.
The session list starts compact. Press `s` to show or hide the saved source tree
under each session. Shared path prefixes appear once. These rows describe the
whole session and cannot be selected; Enter still opens the session. PgUp/PgDn
scroll a long source tree. Sources come from the backup, not today's config.
Press `/` to filter the current list by name, path or session comment, without
case sensitivity. Comments are matched in full even when clipped on screen.
Space-separated terms must all match. On the session screen, matching sources
remain beneath their session, with the tree shown automatically while filtering.
Clearing the filter restores the chosen display mode. Enter keeps the filter;
Esc clears active input, the current filter and comparison bases before going
back. In unfiltered search results, Esc closes the search. Ctrl-U clears the input. Filters stay on their page
when navigating into a directory and back; they do not search subdirectories.
Press `f` to find files by name across all available sessions (respecting
`--date`). Filename matching ignores case; all space-separated terms must match.
Repeated file versions appear once, using their oldest surviving session.
Version identity includes the original path, content and metadata, as in history.
Results show that session's date and `session-hash/relative/path`, newest first.
Use `/` to filter these results by path or the retained session's comment.
Enter previews the selected version; `r` restores it. A new `f` search replaces
the results, and Left returns to the previous list. Existing list filters do not
restrict the search or change which session is retained.
Encrypted data uses passwords from the environment first and prompts in the
terminal when needed. Set passwords before opening the combined tree with Tab.
Use `hl ./list` for a directory named `list`; command names take priority.

Encryption is optional. Empty directories and file permissions are not saved.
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
# server: https://backup.example.org
directories:
  - /path/to/documents
  - path: /path/to/projects
    exclude:
      - 'node_modules/'
workers: 4
exclude:
  - '*.log'
  - 'cache/'
```

The configuration directory is the local repository. Set `server` to an
HTTP(S) URL for a remote client. Maintenance commands and `serve` always
use the local configuration directory. Relative source paths use that directory.
Command paths use the working directory. Use `/` in Windows YAML paths.

Use `hl --config /path/to/hobalight.conf <command>` for another config.
A `hobalight.conf` beside the executable also takes priority over the home config.
`hl info` shows the config path, storage endpoint and transport.
Use `hl storage-info` for local repository settings,
locks and disk usage.

Settings can also be set with `HOBALIGHT_CONFIG`,
`HOBALIGHT_DIRECTORIES`, `HOBALIGHT_WORKERS`, `HOBALIGHT_EXCLUDE` and
`HOBALIGHT_TRASH_RETENTION_DAYS`. Directory and exclusion values are YAML lists.

## Backup

```sh
hl backup                # all configured files and directories
hl --exclude '*.log' /path/to/documents
```

Backup processes files as it finds them, up to the configured `workers` limit.
Progress uses the number of files found so far until scanning finishes.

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

Backups and object reads populate a shared SQLite index. Opening a cached
directory reads only its children. The first visit to an older session can
require a full scan. Browsing falls back to stored objects if the index is
unavailable. Search and comparison may still scan multiple sessions.

## Find and restore

```sh
hl list
hl find report
hl history /path/to/documents/report.pdf
hl restore <session>
hl restore <session> Documents/report.pdf
hl restore-to <session> . /path/to/recovery
```

Use a session hash from `list`; at least eight unique characters are enough.
Use `hl list <session>` for paths. Single-source sessions
use paths relative to their source and combined sessions use the roots shown
above.
The default restore folder is `./hobalight_restore/<short-hash>/`.
Different existing files are not overwritten.
On filesystems without exclusive rename support (such as exFAT on macOS),
restore copies into an exclusively created destination. Errors and cancellation
remove incomplete output, but a process crash can leave a partial file.
Remove that partial file before retrying.

Use `hl view <file-hash>` to print saved content and
`hl diff <old-session> <new-session>` to compare backups.
Use `hl diff <old-session> <old-path> <new-session> <new-path>`
for two directories or two files. Repeat the session ID for the same backup.

## Check and clean up

```sh
hl verify
hl verify --repair
hl refresh
hl delete <session>
hl gc --dry-run
hl gc
```

`verify` checks saved data. `--repair` looks for valid copies in storage trash. It never reads original source files. `hl refresh` rebuilds the agent’s local session cache.

Deletion asks for confirmation and moves data to trash. `gc` collects unused
data and permanently removes trash older than `retention.trash_days` (default 30).
Use `--dry-run` to preview changes.

After a crash, a `.backup-*` file or `.gc.lock` directory may block operations.
Errors show its path. Remove it only after checking that the related process
has stopped.

Filter sessions by their creation day in local time with `--date YYYY-MM-DD` on
`list`, `find`, `history` or `browse`. For example, `hl list --date 2026-11-07`.
File modification dates do not affect this filter. Stored timestamps and logs
stay in UTC; display and date filtering use the computer's local time zone.

Set all retention limits together in `hobalight.conf`:

```yaml
retention:
  days: 0
  sessions: 0
  trash_days: 30
```

These defaults keep every session. Set `trash_days` to 1–365000 days.
The old top-level `trash_retention_days` is still accepted. Do not set both.
The dedicated trash environment variable overrides `HOBALIGHT_RETENTION`.

Optional session retention is applied only by `gc` (also shown by `gc --dry-run`):

```sh
hl --retention-days 30 --retention-sessions 10 gc --dry-run
```

The standalone storage command accepts flags and environment variables.
Use `HOBALIGHT_CONFIG` for the configuration file, `HOBALIGHT_TRASH_RETENTION_DAYS`
for trash retention (1–365000), or `HOBALIGHT_RETENTION='{days: 30, sessions: 10}'`
for session retention (days 0–365000, sessions nonnegative). Flags take precedence.
Combined maintenance commands read retention settings from the agent config.

For each source, keep sessions within the last 30 days **or** its 10 newest
sessions in each status: completed, completed with errors, and failed.
A combined session uses each source's own status and is kept while any
source needs it. Days mean elapsed 24-hour periods. Omit a rule or use `0`
to disable it; both disabled keeps all sessions. Removed sessions
and unused objects go to trash, subject to `retention.trash_days`. If a
reachable active blob fails its checksum, GC keeps its expired trash copies
available for `verify --repair`.

## Connecting to storage

Run `hl serve --listen 127.0.0.1:55000` on the storage host. On the client, set
`server: http://127.0.0.1:55000` in the agent configuration.
See [storage design](storage-backends.md) for the server command.
All commands share `hobalight.conf`. Backup logs go to `logs/` and the session
cache goes to `sessions/index.sqlite` beside the config. New sessions and
logs record the client name and version. Run `hl refresh` to rebuild the cache
after upgrading. Previous logs remain in `agent-logs/` until moved.
Log names use local time, the client executable and the command, for example
`2026-12-14_17-43-17_hl_backup.log`. A second log in the same second gets
the suffix `_2`. Timestamps inside the log use UTC.

When upgrading, move the config to your repository or set `server` for
a remote client. Check relative paths and use `hl info` before backing up.
The old `storage` key and `HOBALIGHT_STORAGE` have no effect. Remove
`transport` and `storage_binary` and replace `--storage` with `--config`
pointing to the file. Without `server`, clients use the embedded pipe.

Hoba Light checks the layout of `objects/` when opening a store. Clients can still read
older stores. Keep `store_format: 1` while using 1.8 clients and keep
`store.yaml` for earlier versions. Upgrade all clients before creating
a store without those markers.

Commands print results and exit. `view --mode auto|text|hex` prints file content
to stdout without reading keyboard input; use a shell pager if needed.

## MCP

Configure the MCP client to launch the agent over stdio. Use the absolute
binary and configuration paths:

```sh
/path/to/hl --config /path/to/hobalight.conf mcp
```

The server uses the configured storage and transport. Tool output is
structured JSON. Paths refer to the machine running the agent.

| Tool | Operation |
| --- | --- |
| `backup`, `backup_status` | Start a backup and poll its run ID, or set `wait` to wait for the result. Omit `source` to back up every configured source in one session. |
| `list_sessions`, `list_files` | List sessions by time or files by session and optional path. |
| `find`, `file_history` | Search filenames and session comments, or list versions of a file. |
| `read_file`, `diff` | Read a file version by byte ranges or compare two versions, directories or sessions. |
| `restore` | Restore a session, directory or file to a local destination. |
| `info`, `refresh` | Inspect agent settings or rebuild its local session cache. |

By default `backup` returns immediately with a `run_id`. Pass
`{"wait": true}` to receive the final `backup_status` response in the same call.
Check `status` and `error` even when a session was saved. Clients that supply
`_meta.progressToken` receive progress notifications while waiting.

Use `{"wait": true, "timeout": 30}` to wait up to 30 seconds. If the response
still says `running`, the backup continues. Poll `backup_status` with the
returned `run_id`. Omit `timeout` or set it to zero for no server-side wait
limit. Client timeouts still apply.

Only one MCP backup runs at a time per process. Run IDs are local to that
process. Disconnecting cancels an active backup. If the session was already
published, find it with `list_sessions`. To continue reading a truncated file,
pass the returned `next_offset` as `offset` to `read_file`.
Run storage maintenance through the command line.
