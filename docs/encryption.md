# Object encryption, version 1

An encrypted object keeps its original ID, filename and path. Its plaintext is
exactly the old ZIP (B) or YAML (F/S), without reserialization. Plain objects
remain readable. A session may reference plain objects and several keys.

## Wire format

All integer fields are unsigned, big endian. Header (81 bytes):

| Offset | Bytes | Field |
| --- | --- | --- |
| 0 | 4 | ASCII HEB1, HEF1 or HES1 |
| 4 | 16 | Argon2id salt |
| 20 | 4 | Memory in KiB |
| 24 | 4 | Iterations |
| 28 | 1 | Parallelism |
| 29 | 32 | SHA-256("hobalight-key-v1\\0" + derived key) |
| 61 | 20 | Random stream nonce |

Argon2id v19
uses the exact UTF-8 password bytes, no normalization, and outputs 32 bytes.
Defaults: 65536 KiB, 3 iterations, 4 lanes. Readers accept 8192–262144 KiB,
1–6 iterations and 1–8 lanes. Validate before KDF. Per invocation, at most 64
unique KDF profiles are evaluated; at most 32 input secrets are accepted.

The body uses github.com/secure-io/sio-go v0.3.1 STREAM with
XChaCha20-Poly1305 and 16384-byte fragments. The full 81-byte header is AAD.
STREAM authenticates ordering and the final fragment. Use the library, not a
local implementation of framing. Unknown HE types/versions fail closed.
A new random 160-bit stream nonce is generated for every encryption.

## Keys and operation

Set `encryption.enabled: true` to enable encryption. On the first interactive
backup without a fingerprint, enter and confirm the password, then approve
saving the fingerprint. Canceling stops the backup before writing objects.
The saved `v1:`
value encodes the public salt, KDF parameters and key digest as hex, in the
same order as header bytes 4–60. The password is supplied separately.
Existing configurations with separate profile fields still load.

CLI backup, restore and storage maintenance request hidden input when the pool
has no matching password. Enter an empty password to skip a key; reads continue
with independent accessible files, while backup preflight fails before writing.
There are at most three attempts per key. Entered passwords are retained in memory
and tried for later keys. Authentication failure after selecting a key does not
prompt again. Without a terminal, unavailable keys are reported without waiting.
MCP and browse do not prompt; supply secrets before starting them.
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
keys or conflicting content never authorize replacement. Local session caches
are disabled when encryption secrets/profile are configured.

Verify traverses S -> F -> B, checking existing IDs, schemas, chunk order/size,
paths and checksums as well as AEAD. Missing keys/unsupported encryption make
verification incomplete. A failure does not stop independent branches. Restore
publishes each file only after all chunks pass. A shared damaged B affects all
its dependent files. Without a readable S, full session recovery cannot be
claimed; individual F objects remain recoverable with their dependencies.

GC/retention stop before mutation if reachable metadata is unreadable. Repair
must not treat unavailable keys or failed authentication as permission to replace
objects. Future key rotation (not implemented) must atomically replace verified
representations at the same path, preserve plaintext bytes/IDs, account for shared
objects and resume with both old/new keys after interruption. Changing the password
requires re-encryption; old external copies still require the old password.

Legacy plaintext checksums are not authentication. This format does not detect
rollback/deletion of entire sessions without a trusted external inventory, or
replacement with an otherwise valid plaintext representation. Object IDs remain
visible and can reveal equality/known plaintext. Temporary decrypted ZIPs use
private OS temporary files and are removed on close; local restore output and
existing local logs/caches are not encrypted by this feature.
