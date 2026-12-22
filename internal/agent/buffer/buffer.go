// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package buffer keeps the metrics batches the server could not take, on disk, oldest first
// (spec 003, research R10). Records are appended to segment files; a segment is deleted once
// sent, or dropped whole, with the loss reported as a gap, when the buffer passes its bounds.
package buffer

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// Defaults of research R10.
const (
	DefaultMaxAge   = 2 * time.Hour
	DefaultMaxBytes = 64 << 20
	// A segment closes at 4 MB or after 10 minutes of data, so dropping a whole old segment loses
	// at most 10 minutes more than the bounds require.
	segmentBytes = 4 << 20
	segmentSpan  = 10 * time.Minute
)

// Record is one batch: one collection, as sent to the server.
type Record struct {
	At      time.Time // collection time
	Samples int64
	Batch   []byte // snappy-compressed remote-write request
}

// Options bound the buffer.
type Options struct {
	MaxAge   time.Duration
	MaxBytes int64
	Now      func() time.Time
}

// Buffer is the on-disk queue.
type Buffer struct {
	dir  string
	opts Options

	mu       sync.Mutex
	segs     []*segment // oldest first
	gaps     []agentproto.Gap
	failed   error // last write error: the buffer is unavailable until a write succeeds
	off      error // why the segments on disk could not be opened: the buffer then takes nothing
	readPos  int64 // offset of the next record to send in segs[0]
	bytes    int64
	appendTo appendFile
}

// appendFile is the segment being written.
type appendFile interface {
	io.Writer
	io.Closer
}

// segment is one file: records appended, read from the front.
type segment struct {
	seq     int64
	path    string
	size    int64
	first   time.Time // first record's time
	last    time.Time // last record's time
	records int64
	samples int64
}

// header: length of the batch, CRC-32 of the rest, time in milliseconds, samples.
const headerSize = 4 + 4 + 8 + 8

// Open loads the buffer in dir, creating dir if needed. Records left by a previous run are kept;
// a record cut short by a crash ends its segment. A segment that cannot be opened for writing (a
// file system remounted read-only after an I/O error) leaves every file as it is: Open returns, with
// the error, a buffer that holds and takes nothing and says it is unavailable, so the agent still
// starts and sends live data.
func Open(dir string, opts Options) (*Buffer, error) {
	if opts.MaxAge == 0 {
		opts.MaxAge = DefaultMaxAge
	}
	if opts.MaxBytes == 0 {
		opts.MaxBytes = DefaultMaxBytes
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("buffer: %w", err)
	}
	b := &Buffer{dir: dir, opts: opts}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("buffer: %w", err)
	}
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".seg")
		seq, err := strconv.ParseInt(name, 10, 64)
		if !ok || err != nil {
			continue
		}
		s := &segment{seq: seq, path: filepath.Join(dir, e.Name())}
		if err := s.scan(); err != nil {
			return &Buffer{dir: dir, opts: opts, failed: err, off: err}, err
		}
		if s.records == 0 {
			_ = os.Remove(s.path)
			continue
		}
		b.segs = append(b.segs, s)
		b.bytes += s.size
	}
	sort.Slice(b.segs, func(i, j int) bool { return b.segs[i].seq < b.segs[j].seq })
	b.loadGaps()
	if raw, err := os.ReadFile(filepath.Join(dir, "read")); err == nil && len(b.segs) > 0 {
		// The first segment's read position, saved after each record sent; without it, records
		// are sent again, which the server takes as duplicates. It is saved as "<segment> <offset>"
		// and applies only to that segment; a bare offset is the format of older agents.
		seq, pos, ok := parseReadPos(string(raw))
		if ok && (seq == 0 || seq == b.segs[0].seq) && pos <= b.segs[0].size {
			b.readPos = pos
		}
	}
	return b, nil
}

// parseReadPos reads the saved position. seq is 0 for the old format, which names no segment;
// a position saved as "0 0" never matches a segment, since they start at 1.
func parseReadPos(raw string) (seq, pos int64, ok bool) {
	f := strings.Fields(raw)
	var err error
	switch len(f) {
	case 1:
		pos, err = strconv.ParseInt(f[0], 10, 64)
		return 0, pos, err == nil && pos >= 0
	case 2:
		if seq, err = strconv.ParseInt(f[0], 10, 64); err != nil {
			return 0, 0, false
		}
		pos, err = strconv.ParseInt(f[1], 10, 64)
		return seq, pos, err == nil && pos >= 0 && seq > 0
	}
	return 0, 0, false
}

// scan reads a segment's records to learn its span, and cuts a torn last record.
func (s *segment) scan() error {
	f, err := os.OpenFile(s.path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("buffer: %w", err)
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReader(f)
	var off int64
	for {
		rec, n, err := readRecord(r)
		if err != nil {
			break // end of file, or a record cut short: everything after it is gone
		}
		if s.records == 0 {
			s.first = rec.At
		}
		s.last = rec.At
		s.records++
		s.samples += rec.Samples
		off += n
	}
	s.size = off
	return f.Truncate(off)
}

func readRecord(r io.Reader) (Record, int64, error) {
	var h [headerSize]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return Record{}, 0, err
	}
	n := binary.BigEndian.Uint32(h[0:4])
	if n > 64<<20 {
		return Record{}, 0, errors.New("buffer: record too large")
	}
	batch := make([]byte, n)
	if _, err := io.ReadFull(r, batch); err != nil {
		return Record{}, 0, err
	}
	crc := crc32.NewIEEE()
	_, _ = crc.Write(h[8:])
	_, _ = crc.Write(batch)
	if crc.Sum32() != binary.BigEndian.Uint32(h[4:8]) {
		return Record{}, 0, errors.New("buffer: damaged record")
	}
	return Record{
		At:      time.UnixMilli(int64(binary.BigEndian.Uint64(h[8:16]))),
		Samples: int64(binary.BigEndian.Uint64(h[16:24])),
		Batch:   batch,
	}, headerSize + int64(n), nil
}

func encodeRecord(rec Record) []byte {
	out := make([]byte, headerSize+len(rec.Batch))
	binary.BigEndian.PutUint32(out[0:4], uint32(len(rec.Batch)))
	binary.BigEndian.PutUint64(out[8:16], uint64(rec.At.UnixMilli()))
	binary.BigEndian.PutUint64(out[16:24], uint64(rec.Samples))
	copy(out[headerSize:], rec.Batch)
	binary.BigEndian.PutUint32(out[4:8], crc32.ChecksumIEEE(out[8:]))
	return out
}

// Append adds a record at the end. On failure (a full disk) the buffer reports itself
// unavailable and the caller keeps sending live data when it can.
func (b *Buffer) Append(rec Record) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.off != nil {
		b.failed = b.off
		return b.off
	}
	err := b.append(rec)
	b.failed = err
	b.enforce()
	return err
}

func (b *Buffer) append(rec Record) error {
	data := encodeRecord(rec)
	var cur *segment
	if n := len(b.segs); n > 0 {
		cur = b.segs[n-1]
	}
	if cur == nil || cur.size+int64(len(data)) > segmentBytes || rec.At.Sub(cur.first) >= segmentSpan {
		seq := int64(1)
		if cur != nil {
			seq = cur.seq + 1
		}
		if b.appendTo != nil {
			_ = b.appendTo.Close()
			b.appendTo = nil
		}
		cur = &segment{seq: seq, path: filepath.Join(b.dir, fmt.Sprintf("%016d.seg", seq))}
		b.segs = append(b.segs, cur)
	}
	if b.appendTo == nil {
		f, err := os.OpenFile(cur.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			if cur.records == 0 {
				b.segs = b.segs[:len(b.segs)-1]
			}
			return fmt.Errorf("buffer: %w", err)
		}
		b.appendTo = f
	}
	if _, err := b.appendTo.Write(data); err != nil {
		// Torn bytes must not stay: a later append would land after them and replay would stop
		// there for ever. The file goes back to the last whole record.
		_ = b.appendTo.Close()
		b.appendTo = nil
		if cur.records == 0 {
			_ = os.Remove(cur.path)
			b.segs = b.segs[:len(b.segs)-1]
		} else {
			_ = os.Truncate(cur.path, cur.size)
		}
		return fmt.Errorf("buffer: %w", err)
	}
	if cur.records == 0 {
		cur.first = rec.At
	}
	cur.last = rec.At
	cur.records++
	cur.samples += rec.Samples
	cur.size += int64(len(data))
	b.bytes += int64(len(data))
	return nil
}

// enforce drops whole oldest segments past the bounds, recording each as a gap. The segment
// being written is kept, so the newest data is never what goes.
func (b *Buffer) enforce() {
	oldest := b.opts.Now().Add(-b.opts.MaxAge)
	for len(b.segs) > 1 && (b.bytes > b.opts.MaxBytes || b.segs[0].last.Before(oldest)) {
		b.dropFirst()
	}
}

func (b *Buffer) dropFirst() {
	s := b.segs[0]
	// Only what was not sent is lost. Records before readPos were sent.
	unsent, samples, first := s.records, s.samples, s.first
	if b.readPos > 0 {
		unsent, samples, first = b.remaining(s)
	}
	if unsent > 0 {
		b.gaps = append(b.gaps, agentproto.Gap{From: first, To: s.last, Samples: samples})
	}
	b.saveGaps()
	b.removeFirst()
}

// remaining counts the records of s from readPos on.
func (b *Buffer) remaining(s *segment) (records, samples int64, first time.Time) {
	f, err := os.Open(s.path)
	if err != nil {
		return s.records, s.samples, s.first
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Seek(b.readPos, io.SeekStart); err != nil {
		return s.records, s.samples, s.first
	}
	r := bufio.NewReader(f)
	for {
		rec, _, err := readRecord(r)
		if err != nil {
			return records, samples, first
		}
		if records == 0 {
			first = rec.At
		}
		records++
		samples += rec.Samples
	}
}

// Peek returns the oldest record not yet sent.
func (b *Buffer) Peek() (Record, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for len(b.segs) > 0 {
		s := b.segs[0]
		if b.readPos < s.size {
			f, err := os.Open(s.path)
			if err != nil {
				return Record{}, false, fmt.Errorf("buffer: %w", err)
			}
			defer func() { _ = f.Close() }()
			if _, err := f.Seek(b.readPos, io.SeekStart); err != nil {
				return Record{}, false, fmt.Errorf("buffer: %w", err)
			}
			rec, _, err := readRecord(f)
			if err != nil {
				return Record{}, false, fmt.Errorf("buffer: %w", err)
			}
			return rec, true, nil
		}
		if len(b.segs) == 1 {
			return Record{}, false, nil // everything in the segment being written was sent
		}
		b.removeFirst()
	}
	return Record{}, false, nil
}

// Pop marks the record Peek returned as sent.
func (b *Buffer) Pop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.segs) == 0 {
		return
	}
	s := b.segs[0]
	f, err := os.Open(s.path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Seek(b.readPos, io.SeekStart); err != nil {
		return
	}
	if _, n, err := readRecord(f); err == nil {
		b.readPos += n
	}
	if b.readPos >= s.size && len(b.segs) > 1 {
		b.removeFirst()
		return
	}
	if b.readPos >= s.size && len(b.segs) == 1 {
		// All sent: start the next record in a new segment and delete this one.
		if b.appendTo != nil {
			_ = b.appendTo.Close()
			b.appendTo = nil
		}
		b.removeFirst()
		return
	}
	b.saveReadPos()
}

// removeFirst deletes the first segment. The position of what comes next is saved first, with
// its segment: a crash in between resends the removed segment's records (the server takes them
// as duplicates) and never skips unsent ones.
func (b *Buffer) removeFirst() {
	s := b.segs[0]
	b.segs = b.segs[1:]
	b.readPos = 0
	b.saveReadPos()
	_ = os.Remove(s.path)
	b.bytes -= s.size
}

// saveReadPos writes the position atomically, naming the segment it belongs to; 0 when there is
// none, which matches no segment.
func (b *Buffer) saveReadPos() {
	var seq int64
	if len(b.segs) > 0 {
		seq = b.segs[0].seq
	}
	if seq == 0 {
		b.readPos = 0
	}
	writeAtomic(filepath.Join(b.dir, "read"), []byte(strconv.FormatInt(seq, 10)+" "+strconv.FormatInt(b.readPos, 10)))
}

// writeAtomic replaces path with data through a temporary file and a rename.
func writeAtomic(path string, data []byte) {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync() // the bytes reach the disk before the rename does: a power cut leaves the old file or the new one
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return
	}
	_ = os.Rename(tmp, path)
}

// Empty reports whether every record was sent.
func (b *Buffer) Empty() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.segs) == 0 || (len(b.segs) == 1 && b.readPos >= b.segs[0].size)
}

// Gaps returns the gaps not yet reported. They stay, on disk too, until GapsReported says the
// server took them, so a failed report or a restart does not lose them.
func (b *Buffer) Gaps() []agentproto.Gap {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]agentproto.Gap(nil), b.gaps...)
}

// GapsReported forgets the gaps the server took: g, as Gaps returned them. Gaps that came after
// stay.
func (b *Buffer) GapsReported(g []agentproto.Gap) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.gaps = b.gaps[min(len(g), len(b.gaps)):]
	b.saveGaps()
}

func (b *Buffer) gapsPath() string { return filepath.Join(b.dir, "gaps") }

func (b *Buffer) loadGaps() {
	raw, err := os.ReadFile(b.gapsPath())
	if err != nil {
		return
	}
	var g []agentproto.Gap
	if json.Unmarshal(raw, &g) == nil {
		b.gaps = g
	}
}

func (b *Buffer) saveGaps() {
	if len(b.gaps) == 0 {
		_ = os.Remove(b.gapsPath())
		return
	}
	raw, err := json.Marshal(b.gaps)
	if err != nil {
		return
	}
	writeAtomic(b.gapsPath(), raw)
}

// ClearFailed forgets the last write error: something reached the server, or the buffer, since.
func (b *Buffer) ClearFailed() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failed = b.off
}

// State is what the heartbeat reports: ok, buffering or unavailable, and the bytes held.
func (b *Buffer) State() (string, int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case b.failed != nil:
		return agentproto.BufferUnavailable, b.bytes
	case len(b.segs) == 0:
		return agentproto.BufferOK, 0
	}
	return agentproto.BufferBuffering, b.bytes
}

// Close closes the segment being written.
func (b *Buffer) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.appendTo != nil {
		err := b.appendTo.Close()
		b.appendTo = nil
		return err
	}
	return nil
}
