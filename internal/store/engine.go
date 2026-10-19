package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

const (
	manifestName = "MANIFEST"
	lockName     = "LOCK"

	// DefaultSegmentMaxBytes is the size at which the active segment rolls.
	DefaultSegmentMaxBytes = 256 << 20
)

// Options tunes an Engine. The zero value is valid.
type Options struct {
	// SegmentMaxBytes rolls the active segment once it would exceed this size.
	SegmentMaxBytes int64
	// SyncEvery is the fsync policy: 1 = fsync after every write, N = after
	// every N writes, 0 = only on Sync/Close/segment roll. Independently of
	// this value every acknowledged write has already reached the OS
	// (write(2) returned), so it survives a process crash; fsync is what
	// protects against power loss. See docs/adr/0002-fsync-policy.md.
	SyncEvery int
}

type manifest struct {
	FormatVersion int `json:"format_version"`
	ActiveSegment int `json:"active_segment"`
}

type loc struct {
	seg  uint32
	off  int64
	vlen uint32
}

// Engine is a single-writer key/value store. It is not safe for concurrent
// use; the protocol layer drives it from one goroutine.
type Engine struct {
	dir   string
	opts  Options
	lock  *os.File
	segs  map[uint32]*os.File
	sizes map[uint32]int64

	activeID uint32
	active   *os.File
	size     int64 // size of the active segment

	index     map[uint64]loc
	sinceSync int
	failed    bool
	buf       []byte

	// Recovery reports what Open had to do; useful for tests and tooling.
	Recovery RecoveryInfo
}

// RecoveryInfo describes the work performed by Open.
type RecoveryInfo struct {
	Segments       int
	Records        int
	TruncatedBytes int64 // bytes cut from a torn tail of the last segment
}

func segName(id uint32) string { return fmt.Sprintf("seg-%06d.log", id) }

func writeManifest(dir string, m manifest) error {
	b, _ := json.Marshal(m)
	tmp := filepath.Join(dir, manifestName+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, manifestName)); err != nil {
		return err
	}
	return syncDir(dir)
}

func readManifest(dir string) (manifest, error) {
	var m manifest
	b, err := os.ReadFile(filepath.Join(dir, manifestName))
	if errors.Is(err, os.ErrNotExist) {
		return m, ErrNotInitialized
	}
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("%w: MANIFEST unreadable: %v", ErrCorrupt, err)
	}
	if m.FormatVersion != FormatVersion {
		return m, fmt.Errorf("store: unsupported format version %d", m.FormatVersion)
	}
	return m, nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func createSegment(dir string, id uint32) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, segName(id)), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(segHeaderBytes()); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Init creates an empty data dir. With force, an existing engine's own
// files (MANIFEST, seg-*.log) are removed first; nothing else is.
func Init(dir string, force bool) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, manifestName)); err == nil && !force {
		return fmt.Errorf("store: %s is already initialized (use --force to wipe)", dir)
	}
	ids, err := listSegments(dir)
	if err != nil {
		return err
	}
	if len(ids) > 0 && !force {
		return fmt.Errorf("store: %s contains segment files but no MANIFEST (use --force to wipe)", dir)
	}
	for _, id := range ids {
		if err := os.Remove(filepath.Join(dir, segName(id))); err != nil {
			return err
		}
	}
	_ = os.Remove(filepath.Join(dir, manifestName))
	f, err := createSegment(dir, 1)
	if err != nil {
		return err
	}
	f.Close()
	return writeManifest(dir, manifest{FormatVersion: FormatVersion, ActiveSegment: 1})
}

func listSegments(dir string) ([]uint32, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var ids []uint32
	for _, e := range ents {
		var id uint32
		n := e.Name()
		if strings.HasPrefix(n, "seg-") && strings.HasSuffix(n, ".log") {
			if _, err := fmt.Sscanf(n, "seg-%06d.log", &id); err == nil && segName(id) == n {
				ids = append(ids, id)
			}
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

func lockDir(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, lockName), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("store: data dir %s is in use by another process", dir)
	}
	return f, nil
}

// checkSegmentIDs requires the segment ids to be 1..N without gaps and the
// MANIFEST hint to not point past the last file.
func checkSegmentIDs(ids []uint32, m manifest) error {
	if len(ids) == 0 {
		return fmt.Errorf("%w: no segment files", ErrCorrupt)
	}
	for i, id := range ids {
		if id != uint32(i+1) {
			return fmt.Errorf("%w: missing segment %s", ErrCorrupt, segName(uint32(i+1)))
		}
	}
	if m.ActiveSegment > len(ids) {
		return fmt.Errorf("%w: MANIFEST names segment %d but only %d exist", ErrCorrupt, m.ActiveSegment, len(ids))
	}
	return nil
}

// Open opens an initialized data dir, rebuilding the index from the log.
// A torn record at the very end of the last segment (an interrupted append)
// is cut off. Any other invalid data makes Open fail with ErrCorrupt.
func Open(dir string, opts Options) (*Engine, error) {
	if opts.SegmentMaxBytes <= 0 {
		opts.SegmentMaxBytes = DefaultSegmentMaxBytes
	}
	m, err := readManifest(dir)
	if err != nil {
		return nil, err
	}
	lock, err := lockDir(dir)
	if err != nil {
		return nil, err
	}
	e := &Engine{
		dir: dir, opts: opts, lock: lock,
		segs: map[uint32]*os.File{}, sizes: map[uint32]int64{},
		index: map[uint64]loc{},
	}
	if err := e.recover(m); err != nil {
		e.closeFiles()
		return nil, err
	}
	return e, nil
}

func (e *Engine) recover(m manifest) error {
	ids, err := listSegments(e.dir)
	if err != nil {
		return err
	}
	if err := checkSegmentIDs(ids, m); err != nil {
		return err
	}
	for i, id := range ids {
		last := i == len(ids)-1
		f, err := os.OpenFile(filepath.Join(e.dir, segName(id)), os.O_RDWR, 0)
		if err != nil {
			return err
		}
		e.segs[id] = f
		st, err := f.Stat()
		if err != nil {
			return err
		}
		size := st.Size()

		// A crash while creating the last segment can leave a file shorter
		// than its header; rewrite the header.
		if last && size < segHeaderSize {
			if err := f.Truncate(0); err != nil {
				return err
			}
			if _, err := f.WriteAt(segHeaderBytes(), 0); err != nil {
				return err
			}
			if err := f.Sync(); err != nil {
				return err
			}
			e.Recovery.TruncatedBytes += size
			size = segHeaderSize
		}

		seg := id
		res := scanSegment(f, size, false, func(h recHeader, off int64, _ []byte) {
			if h.typ == typePut {
				e.index[h.key] = loc{seg: seg, off: off, vlen: h.vlen}
			} else {
				delete(e.index, h.key)
			}
		})
		e.Recovery.Records += res.records
		if len(res.problems) > 0 {
			p := res.problems[0]
			if !(last && p.kind == probTornTail) {
				return fmt.Errorf("%w: %s %s", ErrCorrupt, segName(id), p)
			}
			if err := saveCutTail(e.dir, id, f, res.validEnd, size); err != nil {
				return err
			}
			if err := f.Truncate(res.validEnd); err != nil {
				return err
			}
			if err := f.Sync(); err != nil {
				return err
			}
			e.Recovery.TruncatedBytes += size - res.validEnd
			size = res.validEnd
		}
		e.sizes[id] = size
	}
	e.Recovery.Segments = len(ids)
	e.activeID = ids[len(ids)-1]
	e.active = e.segs[e.activeID]
	e.size = e.sizes[e.activeID]
	if m.ActiveSegment != int(e.activeID) {
		return writeManifest(e.dir, manifest{FormatVersion: FormatVersion, ActiveSegment: int(e.activeID)})
	}
	return nil
}

// maxSavedTail bounds the rescue copy of a cut tail.
const maxSavedTail = 64 << 20

// saveCutTail preserves the bytes about to be truncated in
// lost-seg-NNNNNN-<offset>.bin. A genuine torn write loses nothing of value,
// but a flipped vlen in the middle of the file looks identical to one (the
// record "extends past EOF"), and in that case the rescue copy is the only
// way to get the following records back. See docs/adr/0003-torn-tail.md.
func saveCutTail(dir string, id uint32, f *os.File, from, size int64) error {
	n := size - from
	if n <= 0 {
		return nil
	}
	if n > maxSavedTail {
		n = maxSavedTail
	}
	buf := make([]byte, n)
	if _, err := f.ReadAt(buf, from); err != nil {
		return err
	}
	path := filepath.Join(dir, fmt.Sprintf("lost-seg-%06d-%d.bin", id, from))
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		return err
	}
	return syncDir(dir)
}

func (e *Engine) closeFiles() {
	for _, f := range e.segs {
		f.Close()
	}
	if e.lock != nil {
		e.lock.Close()
		e.lock = nil
	}
}

// Put stores value under key, replacing any previous value.
func (e *Engine) Put(key uint64, value []byte) error {
	if len(value) > MaxValueLen {
		return ErrValueTooLarge
	}
	off, err := e.append(typePut, key, value)
	if err != nil {
		return err
	}
	e.index[key] = loc{seg: e.activeID, off: off, vlen: uint32(len(value))}
	return nil
}

// Delete removes key. It reports whether the key existed; deleting a
// missing key writes nothing.
func (e *Engine) Delete(key uint64) (bool, error) {
	if e.failed {
		return false, ErrFailed
	}
	if _, ok := e.index[key]; !ok {
		return false, nil
	}
	if _, err := e.append(typeDel, key, nil); err != nil {
		return false, err
	}
	delete(e.index, key)
	return true, nil
}

// Get returns the value for key. The returned slice is owned by the caller.
func (e *Engine) Get(key uint64) ([]byte, bool, error) {
	if e.failed {
		return nil, false, ErrFailed
	}
	l, ok := e.index[key]
	if !ok {
		return nil, false, nil
	}
	rec := make([]byte, recHeaderSize+int(l.vlen))
	if _, err := e.segs[l.seg].ReadAt(rec, l.off); err != nil {
		return nil, false, fmt.Errorf("%w: reading %s@%d: %v", ErrCorrupt, segName(l.seg), l.off, err)
	}
	if !recordValid(rec) {
		return nil, false, fmt.Errorf("%w: checksum mismatch in %s@%d", ErrCorrupt, segName(l.seg), l.off)
	}
	h := parseRecHeader(rec)
	if h.typ != typePut || h.key != key || h.vlen != l.vlen {
		return nil, false, fmt.Errorf("%w: record at %s@%d does not match index", ErrCorrupt, segName(l.seg), l.off)
	}
	return rec[recHeaderSize:], true, nil
}

func (e *Engine) append(typ byte, key uint64, value []byte) (int64, error) {
	if e.failed {
		return 0, ErrFailed
	}
	recSize := int64(recHeaderSize + len(value))
	if e.size > segHeaderSize && e.size+recSize > e.opts.SegmentMaxBytes {
		if err := e.roll(); err != nil {
			e.failed = true
			return 0, err
		}
	}
	e.buf = encodeRecord(e.buf[:0], typ, key, value)
	off := e.size
	_, err := e.active.WriteAt(e.buf, off)
	if cap(e.buf) > 4<<20 {
		e.buf = nil // do not pin large buffers
	}
	if err != nil {
		e.failed = true
		return 0, err
	}
	e.size += recSize
	e.sizes[e.activeID] = e.size
	e.sinceSync++
	if e.opts.SyncEvery > 0 && e.sinceSync >= e.opts.SyncEvery {
		if err := e.Sync(); err != nil {
			e.failed = true
			return 0, err
		}
	}
	return off, nil
}

// roll seals the active segment and starts the next one.
func (e *Engine) roll() error {
	if err := e.Sync(); err != nil {
		return err
	}
	id := e.activeID + 1
	f, err := createSegment(e.dir, id)
	if err != nil {
		return err
	}
	if err := syncDir(e.dir); err != nil {
		f.Close()
		return err
	}
	e.segs[id] = f
	e.sizes[id] = segHeaderSize
	e.activeID, e.active, e.size = id, f, segHeaderSize
	return writeManifest(e.dir, manifest{FormatVersion: FormatVersion, ActiveSegment: int(id)})
}

// Sync flushes the active segment to stable storage.
func (e *Engine) Sync() error {
	e.sinceSync = 0
	return e.active.Sync()
}

// Close syncs and releases the data dir.
func (e *Engine) Close() error {
	var err error
	if e.active != nil && !e.failed {
		err = e.Sync()
	}
	e.closeFiles()
	e.active = nil
	return err
}

// Stats summarises the engine's size.
type Stats struct {
	Keys      int
	Segments  int
	DiskBytes int64
}

func (e *Engine) Stats() Stats {
	var total int64
	for _, s := range e.sizes {
		total += s
	}
	return Stats{Keys: len(e.index), Segments: len(e.segs), DiskBytes: total}
}
