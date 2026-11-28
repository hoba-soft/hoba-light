# Storage design

## Components and transports

`hobalight-agent` runs source scanning, backup, restore, listing and history.
`hobalight-storage` owns object files, deletion, retention, GC and integrity
checks. Their packages do not import one another. Both use `model` for the
object schema, `objectapi` for the wire protocol and `config` for shared settings. Each entry point only calls
its package's CLI. There is no combined executable.

For a local `storage` path the agent launches the sibling storage executable.
`transport: pipe` (default) sends HTTP over anonymous stdin/stdout pipes between
processes. `transport: tcp` sends the same requests over loopback TCP. The child
selects a port in 49152–65535 and tries another if it is occupied. It exits when
the agent closes the channel. Override the executable with `storage_binary` or
`HOBALIGHT_STORAGE_BINARY`; select transport with `HOBALIGHT_TRANSPORT`.

For an `http://` or `https://` storage URL the agent connects directly to that URL.
No local child is started. URL base paths are supported. A standalone server:

```sh
hobalight-storage --config server.conf serve --transport tcp --listen 127.0.0.1:55000
```

The listener accepts only loopback addresses. TLS and external access require a
separately configured proxy; the built-in server has no authentication or TLS.
Standalone HTTP mode runs until interrupted; internal `--parent` mode also exits
on stdin EOF. Pipe mode is intended for a parent process, not interactive input.

| Request | Result |
| --- | --- |
| `PUT /objects/{full-id}` | Create opaque bytes; `201`, or `409` if present |
| `GET /objects/{full-id}` | Original object bytes; `200`, or `404` |
| `HEAD /objects/{full-id}` | Object presence and size without downloading bytes; `200`, or `404` |
| `GET /sessions` | JSON array of full `S` object IDs |

The API never decodes objects and never overwrites them. Short IDs, overwrite
parameters and deletion requests are rejected. The agent resolves user-facing
abbreviations from sessions; orphan objects require full IDs. Busy storage returns
`503` with `Retry-After`; the client retries with cancellation and bounded waits.
ZIP downloads use temporary files with random access and are removed on close.

Storage retains a writer guard for the service lifetime after its first request,
including gaps between uploads. Stop the server before running maintenance.
A server started during maintenance retries acquiring its guard on later requests.
`delete`, `gc` and `verify` run directly on the storage host and do not
use this API. The agent uses the API for `browse` and its MCP tools.
`verify --repair` only uses valid copies in storage trash, never source files.

Session listing files belong exclusively to the agent, under
`agent/sessions/<endpoint-hash>/` beside its config. Cache filenames use full session
IDs. Backups and queries populate the cache; `hobalight-agent refresh` rebuilds it
through the object API and removes entries for deleted sessions. Listing always
consults the API for active session IDs. Cache write failures do not fail a saved
backup. Storage neither reads nor writes these files, including any legacy
`sessions/` directory. Agent logs live in `agent-logs/` beside its config.

## Format

```text
store.yaml                      store format
objects/<first two hash chars>/<hash>B
objects/<first two hash chars>/<hash>F
objects/<first two hash chars>/<hash>S
trash/<id>-<unique-suffix>.<reason>
```

- `B`: ZIP with one `data` entry. Its ID hashes the original content.
- `F`: YAML file metadata with ordered `chunks` (`blob` ID and uncompressed `size`).
  Whole files use one chunk, including an empty blob for empty files. Readers also
  accept legacy `blob` metadata, using the file size for its single chunk.
  Its ID hashes path, size and timestamps. Newly written file metadata also
  contains a versioned checksum of the ordered chunk IDs and sizes. This
  detects changes to the chunk list while the checksum is present. Older
  objects remain readable and are reused without rewriting; older agents
  do not verify the new checksum. Failed files store an error without
  content references.
- `S`: YAML session with start time and file IDs. Single-source sessions record
  one source; combined sessions record the source list and outcome of each
  source. Its ID hashes the exact YAML bytes. Session references are rebuildable
  listing caches.

IDs use SHA-256 plus a type suffix. Internal links use full IDs. Stored paths use
`/` and timestamps use UTC. File metadata and session objects are the source of
truth. GC follows every active `S -> F -> B` link, even without session references.

## Backend contract

Keys are slash-separated paths relative to the storage root. `.` is the root.
Directory entries contain basenames; remote providers may use logical prefixes.
All methods must support concurrent calls. Missing data must wrap `fs.ErrNotExist`.

- `Read` loads small metadata. `Open` returns a reader with random access and a
  stable size for ZIP reads. Callers must close it. Remote readers can use range
  requests or a temporary file.
- `Create` publishes a complete new object atomically and returns `fs.ErrExist`
  if its key already exists, including identical content. Backup uses this
  operation; metadata conflicts are errors, never replacements. The filesystem
  adapter stages complete bytes and publishes using an exclusive rename on
  macOS, Linux and Windows (hard-link fallback on older Linux/other systems).
  Unsupported operations fail without exposing partial data or overwriting.
- `Write` consumes the stream before returning and publishes complete data only.
  Safe writes reject links, non-regular targets and unsafe parent paths.
- `Stat` follows links; `Inspect` does not. Providers without links may use the
  same implementation for both. `EnsureNamespace` creates a safe namespace.
- `Scan` lists immediate children, handling pages internally. Propagate errors;
  `errStopStorageScan` means a successful early stop. `Walk` follows
  `io/fs.WalkDirFunc` rules, including errors and `SkipDir`, without following links.
- `Reserve` reserves a unique key using the pattern's `*`. `Move` may copy then
  delete, but must keep the source if the copy fails. `Remove` removes one entry.

Use streamed uploads and local temporary files to keep memory use bounded.
The optional `localStorageStaging` interface lets local storage stage files on
its own volume and publish by rename. Callers clean up staging files.

## Coordination

`BeginWrite` allows concurrent API services but excludes maintenance.
`BeginMaintenance` excludes writers and other maintenance until released.
Failed acquisition must clean up its own locks. `Activity` reports both states.
Providers must meet these guarantees or refuse the operation; marker objects
alone are not a safe lock for every remote service.

Local storage uses `.backup-*` files and a `.gc.lock` directory. Crash recovery
is manual; see [usage](usage.md#check-and-clean-up).

Provider SDKs, retries, pagination and upload sessions belong in the adapter.
Source scans, restore destinations and comparison scratch files stay local.
Storage unit tests exercise filesystem and in-memory backends;
integration tests cover the filesystem and real CLI.

## Chunking

Only the agent chooses chunk boundaries. Storage and the HTTP API do not need
chunking settings to store, restore, verify or collect objects. Every chunk uses
the existing ZIP blob format and SHA-256 content ID, allowing reuse across files
and sessions. GC follows all chunk references; verification checks each blob's
content hash and each reference's declared size.

Readers reject simultaneous `blob` and `chunks`, missing references, invalid IDs,
negative sizes and totals that differ from the file size. A successful empty file
has exactly one zero-length chunk. Restore streams one archive at a time and
removes incomplete output on failure. Existing destination files are compared
chunk by chunk before being reused.

Fixed chunking cuts at the configured byte count. CDC uses a deterministic 64-bit
Gear hash and cuts at the first masked match after `min`, or at `max`. `average`
sets the power-of-two boundary mask; actual sizes depend on the content. The
rolling hash is only used for boundaries; SHA-256 still identifies every blob.
Old binaries do not support the new `chunks` metadata.

Object encryption is shared code in `internal/objectcrypto`, used by the agent
and local maintenance. The object HTTP API remains opaque: IDs and paths do not
change, and passwords/keys are never sent in API requests. Backup verifies a
reused blob rather than trusting presence alone. See [encryption](encryption.md).
