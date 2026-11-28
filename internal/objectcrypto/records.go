package objectcrypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
)

const recordSize = 16 * 1024

// Each object uses a new derived key. Records bind the header, object ID,
// position, and size. A zero-size authenticated record terminates the stream.
type recordStream struct {
	in      io.Reader
	aead    cipher.AEAD
	aad     []byte
	buf     []byte
	pending []byte
	index   uint64
	write   bool
	done    bool
}

func newRecordStream(in io.Reader, key, header []byte, id string, write bool) (*recordStream, error) {
	objectKey, err := hkdf.Key(sha256.New, key, header[56:], "hobalight-object-v2:"+id, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(objectKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	aad := make([]byte, HeaderSize+len(id)+8+4)
	copy(aad, header)
	copy(aad[HeaderSize:], id)
	return &recordStream{in: in, aead: aead, aad: aad, buf: make([]byte, recordSize+aead.Overhead()), write: write}, nil
}

func (s *recordStream) Read(dst []byte) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	if len(s.pending) == 0 {
		if s.done {
			return 0, io.EOF
		}
		if s.index >= 1<<32 {
			return 0, ErrFormat
		}
		binary.BigEndian.PutUint64(s.aad[len(s.aad)-12:], s.index)
		var err error
		if s.write {
			err = s.seal()
		} else {
			err = s.open()
		}
		if err != nil {
			s.done = true
			return 0, err
		}
		s.index++
		if len(s.pending) == 0 {
			return 0, io.EOF
		}
	}
	n := copy(dst, s.pending)
	s.pending = s.pending[n:]
	return n, nil
}

func (s *recordStream) seal() error {
	n, err := io.ReadFull(s.in, s.buf[:recordSize])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return err
	}
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(n))
	copy(s.aad[len(s.aad)-4:], size[:])
	s.pending = s.aead.Seal(size[:], nil, s.buf[:n], s.aad)
	s.done = n == 0
	return nil
}

func (s *recordStream) open() error {
	var size [4]byte
	if _, err := io.ReadFull(s.in, size[:]); err != nil {
		return errors.Join(ErrAuth, err)
	}
	n := binary.BigEndian.Uint32(size[:])
	if n > recordSize {
		return ErrAuth
	}
	copy(s.aad[len(s.aad)-4:], size[:])
	ciphertext := s.buf[:int(n)+s.aead.Overhead()]
	if _, err := io.ReadFull(s.in, ciphertext); err != nil {
		return errors.Join(ErrAuth, err)
	}
	plain, err := s.aead.Open(ciphertext[:0], nil, ciphertext, s.aad)
	if err != nil {
		return ErrAuth
	}
	if n == 0 {
		if _, err := io.ReadFull(s.in, size[:1]); err != io.EOF {
			return errors.Join(ErrAuth, err)
		}
		s.done = true
	}
	s.pending = plain
	return nil
}
