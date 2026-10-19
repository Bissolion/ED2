// Package store implements the Delivery 1 persistent storage engine: an
// append-only segmented log with an in-memory hash index (Bitcask style).
// See docs/SPEC.md and docs/adr/ for the design rationale.
package store

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
)

// On-disk format (version 1). All integers are little-endian.
//
// Segment file:  [segment header (16 B)] [record]*
// Segment header: magic "ED2SEG\0\0" (8 B) | format version u32 | reserved u32
// Record:         crc32c u32 | type u8 | key u64 | vlen u32 | value (vlen B)
//
// The CRC covers every byte of the record after the CRC field itself
// (type, key, vlen and value).
const (
	FormatVersion = 1

	segHeaderSize = 16
	recHeaderSize = 4 + 1 + 8 + 4

	typePut byte = 1
	typeDel byte = 2

	// MaxValueLen bounds a single value. It keeps a corrupted vlen from
	// being mistaken for a legitimate huge record and keeps a record's
	// total size inside int32 on every platform.
	MaxValueLen = 1 << 30
)

var segMagic = [8]byte{'E', 'D', '2', 'S', 'E', 'G', 0, 0}

var crcTable = crc32.MakeTable(crc32.Castagnoli)

var (
	// ErrCorrupt is returned when stored data fails validation.
	ErrCorrupt = errors.New("store: data corruption detected")
	// ErrNotInitialized is returned when the data dir has no MANIFEST.
	ErrNotInitialized = errors.New("store: data dir is not initialized (run init)")
	// ErrValueTooLarge is returned by Put for values above MaxValueLen.
	ErrValueTooLarge = errors.New("store: value too large")
	// ErrFailed is returned once a write error has poisoned the engine.
	ErrFailed = errors.New("store: engine failed after an I/O error; reopen to recover")
)

// encodeRecord appends the encoded record to dst and returns the result.
func encodeRecord(dst []byte, typ byte, key uint64, value []byte) []byte {
	start := len(dst)
	dst = append(dst, make([]byte, recHeaderSize)...)
	h := dst[start:]
	h[4] = typ
	binary.LittleEndian.PutUint64(h[5:], key)
	binary.LittleEndian.PutUint32(h[13:], uint32(len(value)))
	dst = append(dst, value...)
	rec := dst[start:]
	binary.LittleEndian.PutUint32(rec[0:], crc32.Checksum(rec[4:], crcTable))
	return dst
}

type recHeader struct {
	crc  uint32
	typ  byte
	key  uint64
	vlen uint32
}

func parseRecHeader(b []byte) recHeader {
	return recHeader{
		crc:  binary.LittleEndian.Uint32(b[0:]),
		typ:  b[4],
		key:  binary.LittleEndian.Uint64(b[5:]),
		vlen: binary.LittleEndian.Uint32(b[13:]),
	}
}

// recordValid reports whether rec (header+value, exactly the record's
// bytes) has a matching checksum and a known type.
func recordValid(rec []byte) bool {
	if len(rec) < recHeaderSize {
		return false
	}
	h := parseRecHeader(rec)
	if h.typ != typePut && h.typ != typeDel {
		return false
	}
	return crc32.Checksum(rec[4:], crcTable) == h.crc
}

func segHeaderBytes() []byte {
	b := make([]byte, segHeaderSize)
	copy(b, segMagic[:])
	binary.LittleEndian.PutUint32(b[8:], FormatVersion)
	return b
}

func checkSegHeader(b []byte) error {
	if len(b) < segHeaderSize || [8]byte(b[:8]) != segMagic {
		return errors.New("bad segment magic")
	}
	if v := binary.LittleEndian.Uint32(b[8:]); v != FormatVersion {
		return errors.New("unsupported segment format version")
	}
	return nil
}
