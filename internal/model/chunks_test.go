package model

import (
	"math"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestContentFormats(t *testing.T) {
	id := strings.Repeat("a", 64) + "B"
	for _, data := range []string{"size: 3\nblob: " + id, "size: 3\nchunks:\n  - blob: " + id + "\n    size: 3"} {
		var f File
		if err := yaml.Unmarshal([]byte(data), &f); err != nil {
			t.Fatal(err)
		}
		if err := f.ValidateContent(); err != nil {
			t.Fatal(err)
		}
		if got := f.ContentChunks(); len(got) != 1 || got[0] != (Chunk{Blob: id, Size: 3}) {
			t.Fatal(got)
		}
	}
}
func TestRejectInvalidChunks(t *testing.T) {
	id := strings.Repeat("a", 64) + "B"
	cases := map[string]File{
		"missing":        {Identity: Identity{Size: 1}},
		"both":           {Blob: id, Chunks: []Chunk{{Blob: id}}},
		"empty-list":     {Chunks: []Chunk{}},
		"negative-file":  {Identity: Identity{Size: -1}, Blob: id},
		"negative-chunk": {Chunks: []Chunk{{Blob: id, Size: -1}}},
		"short":          {Identity: Identity{Size: 3}, Chunks: []Chunk{{Blob: id, Size: 2}}},
		"long":           {Identity: Identity{Size: 3}, Chunks: []Chunk{{Blob: id, Size: 4}}},
		"overflow":       {Identity: Identity{Size: math.MaxInt64}, Chunks: []Chunk{{Blob: id, Size: math.MaxInt64}, {Blob: id, Size: 1}}},
		"empty-middle":   {Chunks: []Chunk{{Blob: id}, {Blob: id}}},
		"traversal":      {Chunks: []Chunk{{Blob: "../invalid"}}},
		"wrong-kind":     {Chunks: []Chunk{{Blob: strings.Repeat("a", 64) + "F"}}},
		"non-hex":        {Chunks: []Chunk{{Blob: strings.Repeat("z", 64) + "B"}}},
		"failed":         {Identity: Identity{Error: "read failed"}, Chunks: []Chunk{{Blob: id}}},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			if err := f.ValidateContent(); err == nil {
				t.Fatal("accepted malformed file")
			}
		})
	}
	for _, f := range []File{{Chunks: []Chunk{{Blob: id}}}, {Identity: Identity{Error: "failed"}}} {
		if err := f.ValidateContent(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestChunkManifestCanonicalEncodingAndSizes(t *testing.T) {
	f := File{
		Identity: Identity{Size: 8},
		Chunks: []Chunk{
			{Blob: strings.Repeat("a", 64) + "B", Size: 3},
			{Blob: strings.Repeat("b", 64) + "B", Size: 5},
		},
	}
	f.SealChunkManifest()
	if want := "dd2cbb946b7fe651531d070fce35b94a5e73b79fee52292e174c11280238518c"; f.ChunkManifestSHA256 != want {
		t.Fatalf("canonical manifest changed: got %s, want %s", f.ChunkManifestSHA256, want)
	}
	if err := f.ValidateContent(); err != nil {
		t.Fatal(err)
	}
	f.Chunks[0].Size, f.Chunks[1].Size = f.Chunks[1].Size, f.Chunks[0].Size
	if err := f.ValidateContent(); err == nil || !strings.Contains(err.Error(), "manifest checksum") {
		t.Fatalf("accepted changes to the chunk sizes: %v", err)
	}
}
