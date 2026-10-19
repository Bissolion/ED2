package store

import (
	"fmt"
	"io"
	"os"
)

// problemKind classifies what the scanner found at the end of its walk.
type problemKind int

const (
	probNone problemKind = iota
	// probTornTail: a truncated or checksum-failing record that ends at EOF.
	// This is what an interrupted append looks like; safe to cut off.
	probTornTail
	// probMidCorrupt: an invalid record followed by more data. Never
	// silently discarded.
	probMidCorrupt
	// probBadHeader: the segment header itself is invalid.
	probBadHeader
)

type problem struct {
	kind   problemKind
	offset int64
	detail string
}

func (p problem) String() string { return fmt.Sprintf("offset %d: %s", p.offset, p.detail) }

type scanVisitor func(rec recHeader, off int64, value []byte)

type scanResult struct {
	validEnd int64 // end offset of the last valid record before the first problem
	records  int
	problems []problem
}

// scanSegment walks the segment sequentially. When tolerant is false it
// stops at the first problem; when true (verify) it keeps going past
// checksum failures whose length is still trustworthy.
func scanSegment(f *os.File, size int64, tolerant bool, visit scanVisitor) scanResult {
	res := scanResult{}
	if size < segHeaderSize {
		res.problems = append(res.problems, problem{probBadHeader, 0, "segment shorter than its header"})
		return res
	}
	hdr := make([]byte, segHeaderSize)
	if _, err := f.ReadAt(hdr, 0); err != nil {
		res.problems = append(res.problems, problem{probBadHeader, 0, err.Error()})
		return res
	}
	if err := checkSegHeader(hdr); err != nil {
		res.problems = append(res.problems, problem{probBadHeader, 0, err.Error()})
		return res
	}

	r := io.NewSectionReader(f, segHeaderSize, size-segHeaderSize)
	br := newBufReader(r)
	off := int64(segHeaderSize)
	res.validEnd = off
	hb := make([]byte, recHeaderSize)
	var buf []byte
	clean := true // validEnd still tracks the contiguous valid prefix

	for off < size {
		if size-off < recHeaderSize {
			res.problems = append(res.problems, problem{probTornTail, off, "truncated record header"})
			return res
		}
		if _, err := io.ReadFull(br, hb); err != nil {
			res.problems = append(res.problems, problem{probTornTail, off, "read error: " + err.Error()})
			return res
		}
		h := parseRecHeader(hb)
		total := int64(recHeaderSize) + int64(h.vlen)
		if h.vlen > MaxValueLen {
			// Length is untrustworthy: cannot resynchronise.
			kind := probMidCorrupt
			res.problems = append(res.problems, problem{kind, off, fmt.Sprintf("implausible value length %d", h.vlen)})
			return res
		}
		if off+total > size {
			res.problems = append(res.problems, problem{probTornTail, off, "truncated record body"})
			return res
		}
		if cap(buf) < int(total) {
			buf = make([]byte, total)
		}
		rec := buf[:total]
		copy(rec, hb)
		if _, err := io.ReadFull(br, rec[recHeaderSize:]); err != nil {
			res.problems = append(res.problems, problem{probTornTail, off, "read error: " + err.Error()})
			return res
		}
		if !recordValid(rec) {
			kind := probMidCorrupt
			if off+total == size {
				kind = probTornTail
			}
			res.problems = append(res.problems, problem{kind, off, "checksum mismatch or unknown record type"})
			if kind == probTornTail || !tolerant {
				return res
			}
			clean = false
			off += total
			continue
		}
		if visit != nil {
			visit(h, off, rec[recHeaderSize:])
		}
		res.records++
		off += total
		if clean {
			res.validEnd = off
		}
	}
	return res
}
