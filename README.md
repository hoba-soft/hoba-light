# Hoba Light

A command-line backup tool for Linux, Windows and macOS. The code was developed with AI assistance. Human review is incomplete.

## Quick start

[Install Hoba Light](docs/installation.md), then back up a directory and browse its snapshots.

```sh
hobalight backup /path/to/documents
hobalight browse
```

Use `hobalight list` to find a session ID and `hobalight restore-to <session-id> . /path/to/restore` to restore the whole session.

## Local and remote backups

The combined `hobalight` executable handles backups, restores and storage maintenance. With a local path in `storage`, it runs storage and the filesystem plugin in the same process. With an HTTP(S) URL, it sends backups to that storage endpoint.

For a separate deployment, run `hobalight-storage serve` and configure `hobalight-agent` with its URL. Keep `hobalight-plugin-fs` beside the agent. The storage listener binds to loopback. Set up an authenticated TLS proxy for access from other machines.

Filesystem discovery and backup run concurrently. The `workers` setting limits parallel file processing.

## Encryption

Encryption is off by default. Set `encryption.enabled: true` in the agent config. On the first interactive backup, enter a password and confirm saving its fingerprint. After saving the fingerprint, use `HOBALIGHT_PASSWORD` for unattended backups.

Individual sources can override the global setting. Enabling encryption applies to new objects. Use `hobalight reencrypt` to migrate existing active objects. See the [encryption guide](docs/encryption.md) for password slots, restore and key rotation.

## MCP

Configure your MCP client to launch `hobalight mcp` or `hobalight-agent mcp` over stdio. See [MCP setup and tools](docs/usage.md#mcp).

## Documentation

- [Usage and configuration](docs/usage.md)
- [Storage design](docs/storage-backends.md)
- [Development](CONTRIBUTING.md)
- [MIT License](LICENSE)
