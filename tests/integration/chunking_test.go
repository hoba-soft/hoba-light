package integration

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestChunkModesThroughCLI(t *testing.T) {
	for _, transport := range []string{"pipe", "tcp"} {
		t.Run(transport, func(t *testing.T) {
			if transport == "tcp" {
				requireLoopback(t)
			}
			c := newCLI(t)
			data := bytes.Repeat([]byte("a line spanning chunk boundaries\n"), 32768)
			var sessions []string
			for i, policy := range []string{"{mode: whole}", "{mode: fixed, size: 65536}", "{mode: cdc, min: 16384, average: 32768, max: 65536}"} {
				env := map[string]string{"HOBALIGHT_TRANSPORT": transport, "HOBALIGHT_CHUNKING": policy}
				// New paths force new file metadata while retaining older snapshots.
				name := fmt.Sprintf("mode-%d.txt", i)
				writeFile(t, filepath.Join(c.source, name), data)
				writeFile(t, filepath.Join(c.source, fmt.Sprintf("empty-%d", i)), nil)
				out, err := c.command(env, "backup", c.source)
				if err != nil {
					t.Fatalf("backup %s: %v\n%s", policy, err, out)
				}
				sid := latestRef(c.refs()).Session
				sessions = append(sessions, sid)
				fid := fileIDAt(t, c, sid, "/"+name)
				var f File
				decodeFile(t, c.object(fid), &f)
				if f.Blob != "" || len(f.Chunks) == 0 {
					t.Fatal("new file not encoded as chunks")
				}
				if i == 0 && len(f.Chunks) != 1 || i > 0 && len(f.Chunks) < 2 {
					t.Fatal("wrong chunk count", len(f.Chunks))
				}
				out, err = c.command(env, "view", "--mode=text", fid)
				must(t, err)
				if !strings.Contains(out, string(data)) {
					t.Fatal("view lost content across boundaries")
				}
				// Restore policy deliberately differs from the upload policy.
				env["HOBALIGHT_CHUNKING"] = "{mode: whole}"
				dest := filepath.Join(c.root, fmt.Sprintf("restore-%d", i))
				out, err = c.command(env, "restore-to", sid, ".", dest)
				if err != nil {
					t.Fatalf("restore: %v\n%s", err, out)
				}
				for j := 0; j <= i; j++ {
					if !bytes.Equal(readFile(t, filepath.Join(dest, fmt.Sprintf("mode-%d.txt", j))), data) {
						t.Fatal("mixed snapshot differs")
					}
				}
				c.ok("verify", sid)
			}
			// Changed content under a different chunking policy stays diffable.
			changed := append([]byte("inserted line\n"), data...)
			path := filepath.Join(c.source, "mode-0.txt")
			writeFile(t, path, changed)
			later := time.Now().Add(time.Hour)
			must(t, os.Chtimes(path, later, later))
			env := map[string]string{"HOBALIGHT_TRANSPORT": transport, "HOBALIGHT_CHUNKING": "{mode: fixed, size: 65536}"}
			out, err := c.command(env, "backup", c.source)
			if err != nil {
				t.Fatalf("backup: %v\n%s", err, out)
			}
			current := latestRef(c.refs()).Session
			out, err = c.command(env, "diff", sessions[0], "mode-0.txt", current, "mode-0.txt")
			must(t, err)
			requireOutput(t, out, "+inserted line")
			// Real storage commands must retain shared chunks after deleting old roots.
			for _, sid := range sessions {
				c.ok("delete", "--force", sid)
			}
			c.ok("gc")
			c.ok("verify", current)
			dest := filepath.Join(c.root, "final")
			out, err = c.command(env, "restore-to", current, ".", dest)
			if err != nil {
				t.Fatalf("after GC: %v\n%s", err, out)
			}
			if !bytes.Equal(readFile(t, filepath.Join(dest, "mode-0.txt")), changed) {
				t.Fatal("GC broke content")
			}
		})
	}
}

func TestVerifyAndRestoreRejectReorderedChunkManifest(t *testing.T) {
	c := newCLI(t)
	writeFile(t, filepath.Join(c.source, "data"), []byte("first---second--"))
	env := map[string]string{"HOBALIGHT_CHUNKING": "{mode: fixed, size: 8}"}
	_, err := c.command(env, "backup", c.source)
	must(t, err)
	session := latestRef(c.refs()).Session
	id := fileIDAt(t, c, session, "/data")
	var f File
	decodeFile(t, c.object(id), &f)
	if f.ChunkManifestSHA256 == "" || len(f.Chunks) != 2 || f.Chunks[0].Blob == f.Chunks[1].Blob {
		t.Fatalf("expected two distinct sealed chunks, got %+v", f)
	}
	c.ok("verify", session)
	f.Chunks[0], f.Chunks[1] = f.Chunks[1], f.Chunks[0]
	yamlFile(t, c.object(id), f)
	c.fails("chunk manifest checksum mismatch", "verify", session)
	dest := filepath.Join(c.root, "restore")
	c.fails("chunk manifest checksum mismatch", "restore-to", session, ".", dest)
	if _, err = os.Stat(filepath.Join(dest, "data")); !os.IsNotExist(err) {
		t.Fatalf("restore published a file from corrupted metadata: %v", err)
	}
}
