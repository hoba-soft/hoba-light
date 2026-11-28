// Package sourceplugin implements the file source protocol and its filesystem handler.
package sourceplugin

import (
	"github.com/hoba-soft/hoba-light/internal/model"
)

// The service name versions the protocol. The same RPC stream runs over stdio
// or an in-memory connection. Scan and file reads can proceed concurrently.
const service = "SourceV1"
const method = service + "."

const chunkSize = 64 * 1024

type ScanRequest struct {
	Source  string
	Storage string
	State   []string
	Exclude []string
}

type ScanRoot struct {
	Directory  string
	SingleFile bool
}

type Entry struct {
	Path      string
	ID        uint64
	Metadata  model.Identity
	Directory bool
	Error     string
}

type ScanReply struct {
	Entries []Entry
	Done    bool
	Error   string
}

type ReadReply struct {
	Data []byte
	EOF  bool
}
