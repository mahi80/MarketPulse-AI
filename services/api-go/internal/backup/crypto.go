package backup

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const (
	// EncryptedMagic identifies an authenticated encrypted backup stream.
	// The header is EncryptedMagic followed by a random archiveIDSize-byte ID.
	EncryptedMagic = "MPBAE2\n"
	archiveIDSize  = 16
	chunkSize      = 1 << 20
	keySize        = 32
)

// ErrDecrypt marks wrong keys or tampered encrypted archives.
var ErrDecrypt = errors.New("backup: decrypt failed (wrong key or tampered archive)")

// NewKey returns a cryptographically random 32-byte AES-256 key.
func NewKey() ([]byte, error) {
	k := make([]byte, keySize)
	if _, err := io.ReadFull(rand.Reader, k); err != nil {
		return nil, fmt.Errorf("backup: generate key: %w", err)
	}
	return k, nil
}

// ReadKeyFile loads a 32-byte key from a file. Accepted encodings are raw 32
// bytes, 64 hex characters, or base64 (standard or raw). Errors never include
// key material.
func ReadKeyFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("backup: read key file: %w", err)
	}
	trimmed := strings.TrimSpace(string(raw))
	var key []byte
	switch {
	case len(raw) == keySize:
		key = append([]byte(nil), raw...)
	case len(trimmed) == 2*keySize:
		key, err = hex.DecodeString(trimmed)
		if err != nil {
			return nil, errors.New("backup: key file is not valid hex or base64")
		}
	case len(trimmed) > 0:
		if k, derr := base64.StdEncoding.DecodeString(trimmed); derr == nil && len(k) == keySize {
			key = k
		} else if k, derr := base64.RawStdEncoding.DecodeString(trimmed); derr == nil && len(k) == keySize {
			key = k
		}
	}
	if len(key) != keySize {
		return nil, errors.New("backup: key file must decode to exactly 32 bytes")
	}
	return key, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != keySize {
		return nil, errors.New("backup: encryption key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func chunkAAD(archiveID []byte, index int, final bool) []byte {
	fin := byte('0')
	if final {
		fin = '1'
	}
	aad := make([]byte, 0, len("MPBAE2:")+len(archiveID)+1+20+2)
	aad = append(aad, "MPBAE2:"...)
	aad = append(aad, archiveID...)
	aad = append(aad, ':')
	aad = strconv.AppendInt(aad, int64(index), 10)
	aad = append(aad, ':')
	aad = append(aad, fin)
	return aad
}

func sealChunk(gcm cipher.AEAD, w io.Writer, archiveID []byte, index int, plain []byte, final bool) error {
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return err
	}
	ct := gcm.Seal(nil, nonce, plain, chunkAAD(archiveID, index, final))
	frame := make([]byte, 4+len(nonce)+len(ct))
	binary.BigEndian.PutUint32(frame[:4], uint32(len(nonce)+len(ct)))
	copy(frame[4:], nonce)
	copy(frame[4+len(nonce):], ct)
	_, err := w.Write(frame)
	return err
}

// SealStream encrypts and authenticates r into w using AES-256-GCM in 1 MiB
// chunks. A random per-archive ID is written in the header and bound into every
// chunk's AAD along with the chunk index and final-chunk marker, so reordering,
// truncation, appended frames and chunks swapped between archives are rejected.
// The key is never written.
func SealStream(w io.Writer, r io.Reader, key []byte) error {
	gcm, err := newGCM(key)
	if err != nil {
		return err
	}
	archiveID := make([]byte, archiveIDSize)
	if _, err := io.ReadFull(rand.Reader, archiveID); err != nil {
		return err
	}
	if _, err := io.WriteString(w, EncryptedMagic); err != nil {
		return err
	}
	if _, err := w.Write(archiveID); err != nil {
		return err
	}
	br := bufio.NewReaderSize(r, chunkSize)
	buf := make([]byte, chunkSize)
	index := 0
	for {
		n := 0
		for n < chunkSize {
			m, rerr := br.Read(buf[n:])
			n += m
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				return rerr
			}
			if m == 0 {
				break
			}
		}
		peek, perr := br.Peek(1)
		if len(peek) > 0 {
			if err := sealChunk(gcm, w, archiveID, index, buf[:n], false); err != nil {
				return err
			}
			index++
			continue
		}
		if perr != nil && perr != io.EOF {
			return perr
		}
		return sealChunk(gcm, w, archiveID, index, buf[:n], true)
	}
}

// DecryptStream verifies and decrypts an encrypted backup stream from r to w.
func DecryptStream(w io.Writer, r io.Reader, key []byte) error {
	gcm, err := newGCM(key)
	if err != nil {
		return err
	}
	br := bufio.NewReaderSize(r, chunkSize+64)
	magic := make([]byte, len(EncryptedMagic))
	if _, err := io.ReadFull(br, magic); err != nil || string(magic) != EncryptedMagic {
		return ErrDecrypt
	}
	archiveID := make([]byte, archiveIDSize)
	if _, err := io.ReadFull(br, archiveID); err != nil {
		return ErrDecrypt
	}
	index := 0
	for {
		var hdr [4]byte
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return ErrDecrypt
		}
		frameLen := int(binary.BigEndian.Uint32(hdr[:]))
		if frameLen < gcm.NonceSize()+gcm.Overhead() || frameLen > chunkSize+gcm.NonceSize()+gcm.Overhead() {
			return ErrDecrypt
		}
		frame := make([]byte, frameLen)
		if _, err := io.ReadFull(br, frame); err != nil {
			return ErrDecrypt
		}
		_, perr := br.Peek(4)
		final := false
		switch {
		case perr == io.EOF:
			final = true
		case perr == nil || perr == bufio.ErrBufferFull:
			final = false
		default:
			return ErrDecrypt
		}
		nonce := frame[:gcm.NonceSize()]
		ct := frame[gcm.NonceSize():]
		plain, oerr := gcm.Open(nil, nonce, ct, chunkAAD(archiveID, index, final))
		if oerr != nil {
			return ErrDecrypt
		}
		if _, werr := w.Write(plain); werr != nil {
			return werr
		}
		index++
		if final {
			if extra, _ := br.Peek(1); len(extra) > 0 {
				return ErrDecrypt
			}
			return nil
		}
	}
}
