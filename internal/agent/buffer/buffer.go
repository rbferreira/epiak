// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package buffer keeps the metrics batches the server could not take, on disk, oldest first
// (spec 003, research R10). Records are appended to segment files; a segment is deleted once
// sent, or dropped whole, with the loss reported as a gap, when the buffer passes its bounds.
package buffer

import (
	"bufio"
	"encoding/binary"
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
	readPos  int64 // offset of the next record to send in segs[0]
	bytes    int64
	appendTo *os.File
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
// a record cut short by a crash ends its segment.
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
			return nil, err
		}
		if s.records == 0 {
			_ = os.Remove(s.path)
			continue
		}
		b.segs = append(b.segs, s)
		b.bytes += s.size
	}
	sort.Slice(b.segs, func(i, j int) bool { return b.segs[i].seq < b.segs[j].seq })
	if raw, err := os.ReadFile(filepath.Join(dir, "read")); err == nil && len(b.segs) > 0 {
		// The first segment's read position, saved after each record sent; without it, records
		// are sent again, which the server takes as duplicates.
		if pos, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64); err == nil && pos <= b.segs[0].size {
			b.readPos = pos
		}
	}
	return b, nil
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
		// A partial record is cut at the next Open; this one does not count.
		_ = b.appendTo.Close()
		b.appendTo = nil
		if cur.records == 0 {
			_ = os.Remove(cur.path)
			b.segs = b.segs[:len(b.segs)-1]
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
	_ = os.Remove(s.path)
	b.bytes -= s.size
	b.segs = b.segs[1:]
	b.readPos = 0
	b.saveReadPos()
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
		b.removeFirstSent()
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
		b.removeFirstSent()
		return
	}
	if b.readPos >= s.size && len(b.segs) == 1 {
		// All sent: start the next record in a new segment and delete this one.
		if b.appendTo != nil {
			_ = b.appendTo.Close()
			b.appendTo = nil
		}
		_ = os.Remove(s.path)
		b.bytes -= s.size
		b.segs = nil
		b.readPos = 0
	}
	b.saveReadPos()
}

func (b *Buffer) removeFirstSent() {
	s := b.segs[0]
	_ = os.Remove(s.path)
	b.bytes -= s.size
	b.segs = b.segs[1:]
	b.readPos = 0
	b.saveReadPos()
}

func (b *Buffer) saveReadPos() {
	_ = os.WriteFile(filepath.Join(b.dir, "read"), []byte(strconv.FormatInt(b.readPos, 10)), 0o600)
}

// Empty reports whether every record was sent.
func (b *Buffer) Empty() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.segs) == 0 || (len(b.segs) == 1 && b.readPos >= b.segs[0].size)
}

// TakeGaps returns the gaps not yet reported and forgets them. Give them back with ReturnGaps if
// reporting fails.
func (b *Buffer) TakeGaps() []agentproto.Gap {
	b.mu.Lock()
	defer b.mu.Unlock()
	g := b.gaps
	b.gaps = nil
	return g
}

// ReturnGaps puts back gaps whose report failed.
func (b *Buffer) ReturnGaps(g []agentproto.Gap) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.gaps = append(g, b.gaps...)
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
