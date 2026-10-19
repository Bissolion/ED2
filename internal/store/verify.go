package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Report is the outcome of Verify.
type Report struct {
	Segments   int      `json:"segments"`
	Records    int      `json:"records"`
	LiveKeys   int      `json:"live_keys"`
	Bytes      int64    `json:"bytes"`
	TornTail   bool     `json:"torn_tail"` // recoverable: Open would truncate it
	Problems   []string `json:"problems"`
	Warnings   []string `json:"warnings"`
	Consistent bool     `json:"consistent"`
}

// OK reports whether the data dir has no corruption. A torn tail is only a
// warning: it is the expected trace of an interrupted append.
func (r *Report) OK() bool { return len(r.Problems) == 0 }

// Verify re-reads every record of every segment, checks all checksums and
// the segment layout, rebuilds the index and cross-checks each live key
// against it. It never modifies the data dir.
func Verify(dir string) (*Report, error) {
	m, err := readManifest(dir)
	if err != nil {
		if errors.Is(err, ErrNotInitialized) {
			return nil, err
		}
		return &Report{Problems: []string{err.Error()}, Warnings: []string{}}, nil
	}
	lock, err := lockDir(dir)
	if err != nil {
		return nil, err
	}
	defer lock.Close()

	rep := &Report{Problems: []string{}, Warnings: []string{}}
	ids, err := listSegments(dir)
	if err != nil {
		return nil, err
	}
	if err := checkSegmentIDs(ids, m); err != nil {
		rep.Problems = append(rep.Problems, err.Error())
		return rep, nil
	}

	index := map[uint64]loc{}
	files := map[uint32]*os.File{}
	defer func() {
		for _, f := range files {
			f.Close()
		}
	}()
	for i, id := range ids {
		last := i == len(ids)-1
		f, err := os.Open(filepath.Join(dir, segName(id)))
		if err != nil {
			return nil, err
		}
		files[id] = f
		st, err := f.Stat()
		if err != nil {
			return nil, err
		}
		rep.Bytes += st.Size()
		seg := id
		res := scanSegment(f, st.Size(), true, func(h recHeader, off int64, _ []byte) {
			if h.typ == typePut {
				index[h.key] = loc{seg: seg, off: off, vlen: h.vlen}
			} else {
				delete(index, h.key)
			}
		})
		rep.Records += res.records
		for _, p := range res.problems {
			msg := fmt.Sprintf("%s %s", segName(id), p)
			if last && p.kind == probTornTail {
				rep.TornTail = true
				rep.Warnings = append(rep.Warnings, "torn tail (recoverable): "+msg)
			} else {
				rep.Problems = append(rep.Problems, msg)
			}
		}
	}
	rep.Segments = len(ids)
	rep.LiveKeys = len(index)

	// Cross-check: every indexed location must hold a valid put for its key.
	rep.Consistent = true
	for key, l := range index {
		rec := make([]byte, recHeaderSize+int(l.vlen))
		if _, err := files[l.seg].ReadAt(rec, l.off); err != nil || !recordValid(rec) {
			rep.Consistent = false
			rep.Problems = append(rep.Problems, fmt.Sprintf("key %d: indexed record unreadable at %s@%d", key, segName(l.seg), l.off))
			continue
		}
		if h := parseRecHeader(rec); h.typ != typePut || h.key != key {
			rep.Consistent = false
			rep.Problems = append(rep.Problems, fmt.Sprintf("key %d: index points at foreign record", key))
		}
	}
	return rep, nil
}
