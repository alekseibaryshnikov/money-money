// Package idempotency holds the pieces shared by every idempotent operation.
package idempotency

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

// MaxKeyLength is the longest accepted Idempotency-Key.
const MaxKeyLength = 255

// ErrKeyReused means the key was already used with a different request.
var ErrKeyReused = errors.New("idempotency key reused with a different request")

// Hash fingerprints a request. Each part is length-prefixed so that
// ("ab","c") and ("a","bc") hash differently.
func Hash(parts ...string) []byte {
	h := sha256.New()
	var n [8]byte
	for _, p := range parts {
		binary.BigEndian.PutUint64(n[:], uint64(len(p)))
		h.Write(n[:])
		h.Write([]byte(p))
	}
	return h.Sum(nil)
}

// Key identifies one idempotent request: the client's key plus a fingerprint of the request.
type Key struct {
	Value string
	Hash  []byte
}
