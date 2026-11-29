// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/checkparams"
	"github.com/rbferreira/epiak/internal/version"
)

// How a speed run measures (spec 075). By time, not by amount: a fixed few megabytes ends before
// TCP leaves slow start, and the figure then depends on the moment more than on the link. Each
// direction runs for speedPhase over several connections that keep asking for chunks, and the first
// speedWarmup of it is left out of the rate. A byte cap stops a fast link from moving gigabytes, but
// it only ends a run once speedMinWindow has been counted after the warm-up: measured on a
// 500 Mbit/s link, a cap reached within a second gave a figure that swung from 86 to 548. So the cap
// is soft; twice it is a hard one that ends the phase whatever was counted.
const (
	speedStreams   = 4
	speedPhase     = 8 * time.Second
	speedWarmup    = time.Second
	speedMinWindow = 3 * time.Second
	speedDownCap   = 250 << 20
	speedUpCap     = 60 << 20
	speedDownChunk = 8 << 20
	// An upload chunk is larger than the socket buffers on the way (a few MiB each way): a chunk
	// that fits in them is handed over whole at once and the rate then reads zero until it is
	// answered, which on a slow link is seconds.
	speedUpChunk = 32 << 20
	// speedMinBytes is the least that must be counted after the warm-up for the figure to mean
	// anything; below it the run fails rather than report a guess.
	speedMinBytes = 1 << 20
	// speedRetries is how many times in a row one stream may meet a network error, once data has
	// moved, before it gives up: one reset must not fail a run the other streams measured.
	speedRetries = 2
)

// speedProber measures download and upload against a speed.cloudflare.com-compatible server:
// GET {base}/__down?bytes=N and POST {base}/__up.
type speedProber struct {
	client   *http.Client
	base     *url.URL
	planDown float64 // Mbit/s
	planUp   float64 // 0: upload is measured, not judged
	minPct   float64

	// What a run does; the fields are the constants above, so a test can shorten them.
	phase, warmup time.Duration
	minWindow     time.Duration
	downCap       int64
	upCap         int64
	downChunk     int64
	upChunk       int64
}

func newSpeed(p checkparams.Params) (*speedProber, error) {
	raw := p.URL
	if raw == "" {
		raw = checkparams.SpeedDefaultURL
	}
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	// One TCP connection per stream: over HTTP/2 the streams would share a single connection, and a
	// single connection is what this measures against.
	tr.ForceAttemptHTTP2 = false
	tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	tr.MaxIdleConnsPerHost = speedStreams
	// A proxy that compresses would shrink the zeros and the figure would be the proxy's.
	tr.DisableCompression = true
	pct := float64(p.MinPercent)
	if pct == 0 {
		pct = 70
	}
	return &speedProber{client: &http.Client{Transport: tr}, base: u, planDown: p.PlanDownMbps, planUp: p.PlanUpMbps,
		minPct: pct, phase: speedPhase, warmup: speedWarmup, minWindow: speedMinWindow, downCap: speedDownCap, upCap: speedUpCap,
		downChunk: speedDownChunk, upChunk: speedUpChunk}, nil
}

// meter counts what one direction moved and when: bytes as they arrive (download) or as the body
// reader hands them to the transport (upload), each stamped, so the rate does not step by chunks.
type meter struct {
	warm      time.Duration
	minWindow time.Duration
	cap       int64 // soft: ends the phase once minWindow has been counted
	hardCap   int64 // twice the soft one: ends it whatever was counted
	deadline  time.Time

	mu      sync.Mutex
	first   time.Time // the first byte
	warmEnd time.Time
	total   int64
	post    int64     // counted after the warm-up
	capHit  time.Time // when a cap ended the phase
	ttfb    time.Duration
}

func newMeter(warm, minWindow time.Duration, byteCap int64) *meter {
	return &meter{warm: warm, minWindow: minWindow, cap: byteCap, hardCap: 2 * byteCap}
}

// add counts n bytes that moved at now.
func (m *meter) add(n int64, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// What moves after the phase has ended, or after a cap did, is outside the window it is divided by.
	if !m.capHit.IsZero() || (!m.deadline.IsZero() && now.After(m.deadline)) {
		return
	}
	if m.first.IsZero() {
		m.first = now
		m.warmEnd = now.Add(m.warm)
	}
	m.total += n
	if now.After(m.warmEnd) {
		m.post += n
	}
	if m.capHit.IsZero() && (m.total >= m.hardCap || (m.total >= m.cap && !now.Before(m.warmEnd.Add(m.minWindow)))) {
		m.capHit = now
	}
}

func (m *meter) capped() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.capHit.IsZero()
}

func (m *meter) hasData() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.total > 0
}

func (m *meter) seenTTFB(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d > 0 && (m.ttfb == 0 || d < m.ttfb) {
		m.ttfb = d
	}
}

// transfer is what one direction moved: bytes in the time after the warm-up.
type transfer struct {
	bytes   int64
	elapsed time.Duration
	ttfb    time.Duration // the shortest time to a response
}

func (t transfer) bps() float64 { return float64(t.bytes) * 8 / t.elapsed.Seconds() }

func mbps(bps float64) string { return strconv.FormatFloat(bps/1e6, 'f', 1, 64) }

func (s *speedProber) Run(ctx context.Context) Result {
	defer s.client.CloseIdleConnections()
	start := time.Now()
	down, why := s.measure(ctx, "download", s.downCap, s.downloadChunk)
	if why != "" {
		return fail(start, why)
	}
	r := Result{Latency: down.ttfb, DownloadBps: down.bps()}
	up, why := s.measure(ctx, "upload", s.upCap, s.uploadChunk)
	if why == "" {
		r.UploadBps = up.bps()
	} else if s.planUp > 0 {
		r.Reason = why
		return r
	}
	needDown := s.planDown * s.minPct / 100
	switch {
	case r.DownloadBps/1e6 < needDown:
		r.Reason = coded("speed_down_below", mbps(r.DownloadBps), strconv.FormatFloat(needDown, 'f', 1, 64), strconv.FormatFloat(s.planDown, 'f', -1, 64))
	case s.planUp > 0 && r.UploadBps/1e6 < s.planUp*s.minPct/100:
		r.Reason = coded("speed_up_below", mbps(r.UploadBps), strconv.FormatFloat(s.planUp*s.minPct/100, 'f', 1, 64), strconv.FormatFloat(s.planUp, 'f', -1, 64))
	default:
		r.Up = true
	}
	return r
}

// chunk moves one chunk, counting what moves into the meter.
type chunk func(ctx context.Context, m *meter) error

// shortError is a response that ended cleanly with less than was asked, or an upload the server
// answered without having taken it all: a captive portal or a proxy, not the speed server.
type shortError struct{}

func (shortError) Error() string { return "the answer is shorter than asked" }

type statusError struct{ code int }

func (e *statusError) Error() string { return "HTTP " + strconv.Itoa(e.code) }

// fatalSpeed is a failure that says the server is not a speed server; any other is the network
// misbehaving, which one stream may meet and survive.
func fatalSpeed(err error) bool {
	var st *statusError
	return errors.As(err, &st) || errors.As(err, &shortError{})
}

// stream keeps one connection busy with chunks until ctx ends or a cap is reached. A network error
// after data has moved is tried again on a fresh connection a couple of times.
func stream(ctx context.Context, m *meter, do chunk) error {
	fails := 0
	for ctx.Err() == nil && !m.capped() {
		err := do(ctx, m)
		switch {
		case err == nil:
			fails = 0
		case fatalSpeed(err) || ctx.Err() != nil || !m.hasData() || fails >= speedRetries:
			return err
		default:
			fails++
		}
	}
	return nil
}

// measure runs speedStreams streams for one phase. The phase ends at its deadline, in the middle of
// whatever is in flight, so no slow stream stretches the time the rate is divided by.
func (s *speedProber) measure(ctx context.Context, dir string, byteCap int64, do chunk) (transfer, string) {
	pctx, cancel := context.WithTimeout(ctx, s.phase)
	defer cancel()
	m := newMeter(s.warmup, s.minWindow, byteCap)
	deadline := time.Now().Add(s.phase)
	m.deadline = deadline
	errs := make([]error, speedStreams)
	var wg sync.WaitGroup
	for i := range speedStreams {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := stream(pctx, m, do); err != nil && pctx.Err() == nil {
				errs[i] = err
				if fatalSpeed(err) {
					cancel() // the server is wrong for every stream
				}
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil { // the check's own timeout, not the end of the phase
		return transfer{}, coded("timeout")
	}
	var network error
	for _, err := range errs {
		var st *statusError
		switch {
		case err == nil:
		case errors.As(err, &st):
			return transfer{}, coded("speed_http", strconv.Itoa(st.code))
		case errors.As(err, &shortError{}):
			return transfer{}, coded("speed_too_little", dir)
		case network == nil:
			network = err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// The window runs from the end of the warm-up to the end of the phase, or to the moment a cap
	// ended it. A hard cap inside the warm-up (a link past 10 Gbit/s) is measured over all of it.
	end, from, n := deadline, m.warmEnd, m.post
	if !m.capHit.IsZero() {
		end = m.capHit
		if m.capHit.Before(m.warmEnd) {
			from, n = m.first, m.total
		}
	}
	if m.first.IsZero() || n < speedMinBytes || !end.After(from) {
		if network != nil { // nothing measured, and the network said why
			return transfer{}, reason(network)
		}
		return transfer{}, coded("speed_too_little", dir)
	}
	// A stream that met a network error is forgiven when the others measured enough.
	return transfer{bytes: n, elapsed: end.Sub(from), ttfb: m.ttfb}, ""
}

func (s *speedProber) endpoint(path string, query url.Values) string {
	u := *s.base
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawQuery = query.Encode()
	return u.String()
}

func (s *speedProber) downloadChunk(ctx context.Context, m *meter) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoint("/__down", url.Values{"bytes": {strconv.FormatInt(s.downChunk, 10)}}), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Epiak/"+version.Version)
	sent := time.Now()
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	m.seenTTFB(time.Since(sent))
	if resp.StatusCode != http.StatusOK {
		return &statusError{resp.StatusCode}
	}
	var got int64
	buf := make([]byte, 64<<10)
	for {
		k, err := resp.Body.Read(buf)
		if k > 0 {
			got += int64(k)
			m.add(int64(k), time.Now())
			if m.capped() {
				return nil
			}
		}
		if errors.Is(err, io.EOF) {
			if got < s.downChunk {
				return shortError{}
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// zeros is a request body of zero bytes that counts what the transport takes from it, as it takes
// it: the rate of an upload is the rate bytes are handed to the connection, not whole chunks.
type zeros struct {
	left  atomic.Int64 // read by the transport's goroutine and, after the answer, by ours
	m     *meter
	block []byte
}

// errCapped ends an upload body when a cap has ended the phase: the rest is not sent.
var errCapped = errors.New("speed: the cap ended the phase")

func (z *zeros) Read(p []byte) (int, error) {
	left := z.left.Load()
	if left <= 0 {
		return 0, io.EOF
	}
	if z.m.capped() {
		return 0, errCapped
	}
	k := int(min(int64(len(p)), left, int64(len(z.block))))
	copy(p, z.block[:k])
	z.left.Add(-int64(k))
	z.m.add(int64(k), time.Now())
	return k, nil
}

// uploadChunk sends one chunk. What the rate counts is what the body handed over; the answer is the
// gate: a run whose server answers before taking the chunk, or not 2xx, is no measure of the link.
// A chunk smaller than the socket buffers could be handed over whole while the server reads none of
// it, and then only the status can tell; the chunk is chosen large enough that, in practice, it
// cannot.
func (s *speedProber) uploadChunk(ctx context.Context, m *meter) error {
	body := &zeros{m: m, block: make([]byte, 64<<10)}
	body.left.Store(s.upChunk)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint("/__up", nil), body)
	if err != nil {
		return err
	}
	req.ContentLength = s.upChunk
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("User-Agent", "Epiak/"+version.Version)
	resp, err := s.client.Do(req)
	if err != nil {
		if errors.Is(err, errCapped) {
			return nil
		}
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &statusError{resp.StatusCode}
	}
	if body.left.Load() > 0 { // answered before taking it all; its body may never end
		return shortError{}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return nil
}
