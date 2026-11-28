package model

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"slices"
)

// Chunk references uncompressed bytes in a content-addressed blob.
type Chunk struct {
	Blob string `yaml:"blob"`
	Size int64  `yaml:"size"`
}

// ContentChunks adapts legacy metadata without changing its serialized identity.
func (f File) ContentChunks() []Chunk {
	if f.Blob != "" {
		return []Chunk{{Blob: f.Blob, Size: f.Size}}
	}
	return f.Chunks
}

// SealChunkManifest records a checksum of the ordered references and their sizes.
// It is only used for newly written file metadata. In particular, it does not
// change a file object's path-and-metadata-based identity.
func (f *File) SealChunkManifest() {
	f.ChunkManifestSHA256 = chunkManifestSHA256(f.ContentChunks())
}

func chunkManifestSHA256(chunks []Chunk) string {
	h := sha256.New()
	h.Write([]byte("hobalight-chunk-manifest-v1\x00"))
	var entry [65 + 8]byte
	for _, chunk := range chunks {
		copy(entry[:65], chunk.Blob)
		binary.BigEndian.PutUint64(entry[65:], uint64(chunk.Size))
		h.Write(entry[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (f File) ValidateContent() error {
	if f.Blob != "" && f.Chunks != nil {
		return errors.New("file has both blob and chunks")
	}
	if f.Error != "" {
		if f.Blob != "" || len(f.Chunks) != 0 || f.ChunkManifestSHA256 != "" {
			return errors.New("failed file has content references")
		}
		return nil
	}
	chunks := f.ContentChunks()
	if f.Size < 0 || len(chunks) == 0 {
		return errors.New("invalid file size or missing chunks")
	}
	remaining := f.Size
	for _, c := range chunks {
		if len(c.Blob) != 65 || c.Blob[64] != 'B' {
			return errors.New("invalid blob reference")
		}
		if _, err := hex.DecodeString(c.Blob[:64]); err != nil {
			return errors.New("invalid blob reference")
		}
		if c.Size < 0 || c.Size > remaining || c.Size == 0 && len(chunks) != 1 {
			return errors.New("invalid chunk size")
		}
		remaining -= c.Size
	}
	if remaining != 0 {
		return errors.New("chunk sizes do not match file size")
	}
	if f.ChunkManifestSHA256 != "" && f.ChunkManifestSHA256 != chunkManifestSHA256(chunks) {
		return errors.New("chunk manifest checksum mismatch")
	}
	return nil
}

func (f File) SameContentReferences(other File) bool {
	return slices.EqualFunc(f.ContentChunks(), other.ContentChunks(), func(a, b Chunk) bool { return a.Blob == b.Blob })
}
