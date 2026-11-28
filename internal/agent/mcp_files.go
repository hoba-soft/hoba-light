package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpReadArgs struct {
	FileID    string `json:"file_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Path      string `json:"path,omitempty"`
	Offset    int64  `json:"offset,omitempty" jsonschema:"Starting byte offset from the beginning of the original file, defaults to 0"`
	MaxBytes  int    `json:"max_bytes,omitempty" jsonschema:"Defaults to 65536, maximum 1048576"`
}

type mcpReadResult struct {
	FileID       string `json:"file_id"`
	OriginalPath string `json:"original_path"`
	SizeBytes    int64  `json:"size_bytes"`
	Offset       int64  `json:"offset"`
	NextOffset   *int64 `json:"next_offset,omitempty"`
	Encoding     string `json:"encoding"`
	Data         string `json:"data"`
	Truncated    bool   `json:"truncated"`
}

func readMCPFile(ctx context.Context, s *Agent, args mcpReadArgs) (mcpReadResult, error) {
	limit := args.MaxBytes
	if limit == 0 {
		limit = 64 << 10
	}
	if limit < 0 || limit > 1<<20 {
		return mcpReadResult{}, errors.New("max_bytes must be between 1 and 1048576 when set")
	}
	if args.Offset < 0 {
		return mcpReadResult{}, errors.New("offset must not be negative")
	}
	id, file, err := mcpFileMetadata(s, args.FileID, args.SessionID, args.Path)
	if err != nil {
		return mcpReadResult{}, err
	}
	if file.Error != "" {
		return mcpReadResult{}, fmt.Errorf("file was not backed up: %s", file.Error)
	}
	if args.Offset > file.Size {
		return mcpReadResult{}, errors.New("offset exceeds file size")
	}
	length := min(int64(limit), file.Size-args.Offset)
	data, err := s.readMCPContentRange(ctx, file, args.Offset, length)
	if err != nil {
		return mcpReadResult{}, err
	}
	out := mcpReadResult{
		FileID: id, OriginalPath: file.Path, SizeBytes: file.Size,
		Offset: args.Offset, Encoding: "utf-8",
	}
	if next := args.Offset + length; next < file.Size {
		out.Truncated = true
		out.NextOffset = &next
	}
	if utf8.Valid(data) && bytes.IndexByte(data, 0) == -1 {
		out.Data = string(data)
	} else {
		out.Encoding = "base64"
		out.Data = base64.StdEncoding.EncodeToString(data)
	}
	return out, nil
}

func (s *Agent) readMCPContentRange(ctx context.Context, file File, offset, length int64) ([]byte, error) {
	if length == 0 && file.Size != 0 {
		return nil, nil
	}
	if length < file.Size {
		chunks := file.ContentChunks()
		start := 0
		for offset >= chunks[start].Size {
			offset -= chunks[start].Size
			start++
		}
		end := start
		var size int64
		for size < offset+length {
			size += chunks[end].Size
			end++
		}
		file.Blob, file.Chunks, file.Size = "", chunks[start:end], size
		// The full manifest was validated when loading metadata. The range
		// reader checks content against the selected blob IDs.
		file.ChunkManifestSHA256 = ""
	}

	// Open only overlapping chunks and drain their full contents so the
	// shared reader validates each chunk before returning any preview bytes.
	reader, err := s.openContent(ctx, file)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	if _, err := io.CopyN(io.Discard, reader, offset); err != nil {
		return nil, err
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(reader, data); err != nil {
		return nil, err
	}
	if _, err := io.Copy(io.Discard, reader); err != nil {
		return nil, err
	}
	return data, nil
}

type mcpRestoreArgs struct {
	ID          string `json:"id" jsonschema:"Session or file ID"`
	Path        string `json:"path,omitempty" jsonschema:"Optional relative path inside a session"`
	Destination string `json:"destination,omitempty" jsonschema:"Local destination directory. Defaults to hobalight_restore in the server working directory"`
}

type mcpRestoreResult struct {
	Status          string         `json:"status"`
	Destination     string         `json:"destination"`
	Restored        int            `json:"restored"`
	Failed          int            `json:"failed"`
	Failures        []restoreIssue `json:"failures,omitempty"`
	ErrorsTruncated bool           `json:"errors_truncated,omitempty"`
	Error           string         `json:"error,omitempty"`
}

func registerMCPRestore(server *mcp.Server, a *agentMCP) {
	restore := agentTool(a, restoreMCP)
	destructive := false
	mcp.AddTool(server, &mcp.Tool{
		Name: "restore", Description: "Restore a session, directory or file to a local destination without overwriting different existing data.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args mcpRestoreArgs) (*mcp.CallToolResult, mcpRestoreResult, error) {
		result, err := restore(ctx, args)
		if err != nil {
			if result.Status == "" {
				return nil, result, err
			}
			if result.Error != "" {
				result.Error += "\n"
			}
			result.Error += err.Error()
		}
		return &mcp.CallToolResult{IsError: result.Error != ""}, result, nil
	})
}

func restoreMCP(ctx context.Context, s *Agent, args mcpRestoreArgs) (mcpRestoreResult, error) {
	if args.ID == "" {
		return mcpRestoreResult{}, errors.New("id is required")
	}
	id, err := s.resolveKinds(args.ID, "SF")
	if err != nil {
		return mcpRestoreResult{}, err
	}
	if validID(id, 'F') && args.Path != "" {
		return mcpRestoreResult{}, errors.New("a file hash does not accept a session path")
	}
	result, err := s.restoreWithContext(ctx, id, args.Path, args.Destination, "", io.Discard)
	out := mcpRestoreResult{
		Status: sessionCompleted, Destination: result.destination, Restored: result.count,
		Failed: result.failed, Failures: result.failures, ErrorsTruncated: result.failed > len(result.failures),
	}
	if err != nil {
		out.Status = sessionFailed
		if result.count > 0 {
			out.Status = sessionCompletedWithErrors
		}
		out.Error = err.Error()
	}
	return out, nil
}

type mcpDiffArgs struct {
	OldID   string `json:"old_id"`
	NewID   string `json:"new_id"`
	OldPath string `json:"old_path,omitempty"`
	NewPath string `json:"new_path,omitempty"`
	Mode    string `json:"mode,omitempty" jsonschema:"auto, text or hex"`
}

type mcpTextResult struct {
	Output    string `json:"output"`
	Truncated bool   `json:"truncated"`
}

var errMCPOutputLimit = errors.New("MCP output limit reached")

type mcpTextWriter struct{ bytes.Buffer }

func (w *mcpTextWriter) Write(p []byte) (int, error) {
	const limit = 64 << 10
	if len(p) > limit-w.Len() {
		n, _ := w.Buffer.Write(p[:limit-w.Len()])
		return n, errMCPOutputLimit
	}
	return w.Buffer.Write(p)
}

func (w *mcpTextWriter) WriteString(text string) (int, error) {
	return w.Write([]byte(text))
}

func mcpDiff(ctx context.Context, s *Agent, args mcpDiffArgs) (mcpTextResult, error) {
	if args.OldID == "" || args.NewID == "" {
		return mcpTextResult{}, errors.New("old_id and new_id are required")
	}
	mode := args.Mode
	if mode == "" {
		mode = "auto"
	}
	if mode != "auto" && mode != "text" && mode != "hex" {
		return mcpTextResult{}, errors.New("diff mode must be auto, text or hex")
	}
	var output mcpTextWriter
	err := s.diffTargets(ctx, diffTarget{id: args.OldID, path: args.OldPath}, diffTarget{id: args.NewID, path: args.NewPath}, mode, &output)
	truncated := errors.Is(err, errMCPOutputLimit)
	if truncated {
		err = nil
	}
	return mcpTextResult{Output: output.String(), Truncated: truncated}, err
}

func refreshMCP(_ context.Context, s *Agent, _ struct{}) (mcpTextResult, error) {
	var output bytes.Buffer
	err := s.refresh(&output)
	return mcpTextResult{Output: output.String()}, err
}
