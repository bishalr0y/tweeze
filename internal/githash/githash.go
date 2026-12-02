// Package githash computes git blob object ids, identical to "git hash-object".
//
// A blob id is sha1("blob " + len(content) + "\x00" + content). Because the
// header contains the length, hashing a stream needs the size up front (see
// New); BlobSHA reads its input fully when the size is unknown.
package githash

import (
	"crypto/sha1" //nolint:gosec // git object ids are SHA-1, not a security boundary
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"
)

// New returns a hash.Hash primed with the blob header for content of exactly
// size bytes. Write the content to it and finish with Sum. If the number of
// bytes written differs from size the result matches no real blob, which is
// how callers detect truncated or oversized downloads.
func New(size int64) hash.Hash {
	h := sha1.New() //nolint:gosec // see package comment
	_, _ = fmt.Fprintf(h, "blob %d\x00", size)
	return h
}

// Sum returns the hex object id for a hash created by New.
func Sum(h hash.Hash) string { return hex.EncodeToString(h.Sum(nil)) }

// BlobSHA reads r fully and returns its git blob id.
func BlobSHA(r io.Reader) (string, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	return Bytes(b), nil
}

// Bytes returns the git blob id of b.
func Bytes(b []byte) string {
	h := New(int64(len(b)))
	_, _ = h.Write(b)
	return Sum(h)
}

// FileBlobSHA returns the git blob id of the regular file at path, streaming
// it rather than loading it into memory.
func FileBlobSHA(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	h := New(st.Size())
	n, err := io.Copy(h, f)
	if err != nil {
		return "", err
	}
	if n != st.Size() {
		return "", fmt.Errorf("%s changed while hashing (read %d of %d bytes)", path, n, st.Size())
	}
	return Sum(h), nil
}
