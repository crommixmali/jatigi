package jatigi

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// ID identifies a tenant. Jatigi uses UUIDv7 (RFC 9562) in its canonical
// lowercase text form: time-ordered, so it indexes well in PostgreSQL, and not
// guessable from another tenant's ID.
type ID string

// NewID returns a new UUIDv7. IDs created in different milliseconds sort by
// creation time; IDs created in the same millisecond are random relative to
// each other.
func NewID() ID {
	return newIDAt(time.Now())
}

func newIDAt(t time.Time) ID {
	var b [16]byte
	if _, err := rand.Read(b[6:]); err != nil {
		// crypto/rand only fails if the OS entropy source is broken.
		panic(fmt.Sprintf("jatigi: reading random bytes: %v", err))
	}
	ms := uint64(t.UnixMilli())
	b[0] = byte(ms >> 40)
	b[1] = byte(ms >> 32)
	b[2] = byte(ms >> 24)
	b[3] = byte(ms >> 16)
	b[4] = byte(ms >> 8)
	b[5] = byte(ms)
	b[6] = (b[6] & 0x0f) | 0x70 // version 7
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 9562 variant
	return ID(format(b))
}

// ParseID validates s as a UUID in canonical text form (any version, either
// case) and returns it lowercased.
func ParseID(s string) (ID, error) {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return "", fmt.Errorf("%w: %q", ErrInvalidID, s)
	}
	var b [16]byte
	hexPart := s[0:8] + s[9:13] + s[14:18] + s[19:23] + s[24:36]
	if _, err := hex.Decode(b[:], []byte(hexPart)); err != nil {
		return "", fmt.Errorf("%w: %q", ErrInvalidID, s)
	}
	return ID(format(b)), nil
}

// String returns the ID's text form.
func (id ID) String() string { return string(id) }

func format(b [16]byte) string {
	var dst [36]byte
	hex.Encode(dst[0:8], b[0:4])
	dst[8] = '-'
	hex.Encode(dst[9:13], b[4:6])
	dst[13] = '-'
	hex.Encode(dst[14:18], b[6:8])
	dst[18] = '-'
	hex.Encode(dst[19:23], b[8:10])
	dst[23] = '-'
	hex.Encode(dst[24:36], b[10:16])
	return string(dst[:])
}
