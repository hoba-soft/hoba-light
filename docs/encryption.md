# Object encryption, version 2

An encrypted object keeps its original ID, filename and path. Its plaintext is
exactly the old ZIP (B) or YAML (F/S), without reserialization. Plain objects
remain readable. A session may reference plain objects and several keys.

## FIPS 140-3 deployment

Packaged executables select Go Cryptographic Module v1.0.0
([CMVP certificate #5247](https://csrc.nist.gov/projects/cryptographic-module-validation-program/certificate/5247)).
FIPS mode is enabled by default. The executables warn on stderr if the
expected module or mode is unavailable and continue running. A deployment
assessment must check the module
security policy and operating environment. HTTP endpoints do not protect
transport traffic. Use HTTPS with a TLS endpoint appropriate to your deployment
requirements when transmitting data that needs protection.

## Wire format

Version 2 uses an 88-byte header. Integers are unsigned and big endian.

| Offset | Bytes | Field |
| --- | --- | --- |
| 0 | 4 | ASCII HEB2, HEF2 or HES2 |
| 4 | 16 | Random PBKDF2 salt |
| 20 | 4 | PBKDF2 iteration count |
| 24 | 32 | SHA-256 of the domain label `hobalight-key-v2`, a NUL byte, and the derived key |
| 56 | 32 | Random salt for the per-object key |

PBKDF2-HMAC-SHA-256 derives a 32-byte storage key from the exact password bytes.
New profiles use 600000 iterations. Readers accept 10000–2000000 iterations
and limit each invocation to 64 KDF profiles and 32 secrets.
HKDF-SHA-256 derives a separate AES-256 key for each object encryption from
the storage key, the per-object salt and the object ID.

Each record has a 4-byte plaintext length (up to 16384 bytes), then a random
12-byte nonce, ciphertext and a 16-byte AES-GCM tag. The Go module generates
the nonce. The authenticated data contains the header, object ID, 8-byte
record index and 4-byte length. An authenticated zero-length record ends the
stream. Readers reject truncation, reordering and trailing data. An object
key encrypts at most 2^32 records, including the terminator.

Plain objects remain readable. The unreleased Argon2id/XChaCha version 1
format is rejected. Format versions in object headers and fingerprints allow
future releases to add new readers and writers without changing object IDs.

## Keys and operation

Set `encryption.enabled: true` to enable encryption. On the first interactive
backup without a fingerprint, enter and confirm the password, then approve
saving the fingerprint. Canceling stops the backup before writing objects.
The saved `v2:` value encodes header bytes 4–55 as hex. The password is
supplied separately.

CLI backup, restore and storage maintenance request hidden input when the pool
has no matching password. Enter an empty password to skip a key; reads continue
with independent accessible files, while backup preflight fails before writing.
There are at most three attempts per key. Entered passwords are retained in memory
and tried for later keys. Authentication failure after selecting a key does not
prompt again. Without a terminal, unavailable keys are reported without waiting.
Browse uses the same password pool and can prompt when opening encrypted
sessions or restoring files. Supply passwords before opening the background
file tree with Tab. MCP requires passwords up front.
Use `--ask-password` for an explicit initial prompt, or `HOBALIGHT_PASSWORD` for
unattended operation. All of `HOBALIGHT_PASSWORD`, `HOBALIGHT_PASSWORD_1`, `_2`, etc. contribute to
one password pool for backup, restore and storage maintenance. No slot replaces
another or belongs to a specific key/directory. Gaps are allowed. Duplicate
passwords and empty values are ignored. Suffixes must be positive decimal integers
without leading zeros.
`HOBALIGHT_PASSWORDS` still accepts a JSON array of additional passwords;
`HOBALIGHT_KEYS` accepts a JSON array of hex-encoded 32-byte read keys. Secrets
are not command arguments or config fields. Storage maintenance accepts the same
secrets and `--ask-password`; the opaque storage server does not need keys.

## Per-source profiles

The global `encryption:` profile is optional. Each object entry in `directories`
may have its own `encryption:` profile with the same fields. Missing/null means
inheritance. Use `encryption.enabled: false` to override the global profile
for new objects from a source. Existing objects can be reused in their current
representation. This switch does not convert previously stored objects.

```yaml
directories:
  - path: ./public
  - path: ./private
    encryption:
      fingerprint: <profile fingerprint>
```

F and B use the source profile, otherwise the global profile, otherwise plaintext.
S always uses the global profile only; without it, the session index and source
paths remain public even when some file objects are encrypted. The same applies
to a single-source backup with an override. All required write profiles (including
S) are checked before any backup object is written. Password slot numbers are not
associated with profiles.

An explicitly selected file/subdirectory inherits the nearest configured source
profile. Overlapping sources with different effective keys are rejected before
writing; an explicit parent covering a differently configured child is also
rejected. Back them up separately to avoid order-dependent encryption decisions.

Read keys are selected using each object's profile and key ID, then authenticated.
Key IDs are untrusted hints: no matching key is an unverified object, and failed
authentication can mean a wrong key or corruption. Neither proves its cause.

New objects use the active write key. Existing verified plain/old-key objects
are reusable; enabling encryption does not migrate existing content. Missing
keys or conflicting content never authorize replacement. The local SQLite index includes readable paths, object IDs, sizes and session metadata such as comments and errors, even for encrypted backups. Protect the configuration directory accordingly. File contents and passwords stay out of the index.

Verify traverses S -> F -> B, checking existing IDs, schemas, chunk order/size,
paths and checksums as well as AEAD. Missing keys/unsupported encryption make
verification incomplete. A failure does not stop independent branches. Restore
publishes each file only after all chunks pass. A shared damaged B affects all
its dependent files. Without a readable S, full session recovery cannot be
claimed; individual F objects remain recoverable with their dependencies.

GC/retention stop before mutation if reachable metadata is unreadable. Repair
must not treat unavailable keys or failed authentication as permission to replace
objects.

## Re-encrypt active objects

For a local repository configured in `hl`, run:

```sh
hl reencrypt
```

For a separate storage deployment, stop the server and run
`hl --config /path/to/backups/hobalight.conf reencrypt` on the storage host.

The command encrypts plaintext objects and replaces older encrypted
representations while preserving object IDs. It validates each object before
replacing it. Source passwords come from the usual password pool or a terminal
prompt. Set `HOBALIGHT_NEW_PASSWORD` for unattended runs, or enter the new
password at the prompt.

Save the printed target fingerprint. To resume an interrupted run, pass
`reencrypt --fingerprint <value>` with the same new password. Until the run
finishes, both old and new passwords may be needed. Afterward, set
`encryption.fingerprint` in the agent config for writes that should use this
profile. Trash and external copies are left as they were and may still need the
old passwords.

Legacy plaintext checksums are not authentication. This format does not detect
rollback/deletion of entire sessions without a trusted external inventory, or
replacement with an otherwise valid plaintext representation. Object IDs remain
visible and can reveal equality/known plaintext. Temporary decrypted ZIPs use
private OS temporary files and are removed on close; local restore output and
existing local logs/caches are not encrypted by this feature.
