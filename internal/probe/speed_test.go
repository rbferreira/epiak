// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/checkparams"
)

// speedServer answers as speed.cloudflare.com does, with a few ways to misbehave. Rates are in
// bits per second per connection; with four streams the link carries four times that.
type speedServer struct {
	*httptest.Server
	downSend  atomic.Int64 // bytes of a chunk sent before stalling until the client gives up; -1: all
	downRate  atomic.Int64 // pace a download to this; 0: as fast as it goes
	downBurst atomic.Int64 // bytes of every download sent before the pacing starts
	downFixed atomic.Int64 // when > 0, answer this many bytes whatever was asked, and finish
	downReset atomic.Bool  // the next download is cut dead at once, once
	upRate    atomic.Int64 // read an upload at this pace; 0: as fast as it goes
	upStatus  atomic.Int64
	upHangs   atomic.Bool // answer before reading any of the body, and then not read it
	upBytes   atomic.Int64
	done      chan struct{} // closed at the end of the test, to let hanging handlers go
}

// pace sleeps until n bytes would have gone by at rate bits per second since start.
func pace(start time.Time, n int, rate int64) {
	time.Sleep(time.Until(start.Add(time.Duration(float64(n) * 8 / float64(rate) * float64(time.Second)))))
}

func newSpeedServer(t *testing.T) *speedServer {
	t.Helper()
	s := &speedServer{done: make(chan struct{})}
	s.downSend.Store(-1)
	s.upStatus.Store(http.StatusOK)
	mux := http.NewServeMux()
	mux.HandleFunc("/__down", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
		if s.downReset.CompareAndSwap(true, false) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		if fixed := int(s.downFixed.Load()); fixed > 0 {
			_, _ = w.Write(make([]byte, fixed))
			return
		}
		send := n
		if v := int(s.downSend.Load()); v >= 0 && v < n {
			send = v
		}
		w.Header().Set("Content-Length", strconv.Itoa(n))
		block := make([]byte, 16<<10)
		start, burst, rate := time.Now(), int(s.downBurst.Load()), s.downRate.Load()
		for sent := 0; sent < send; {
			k, err := w.Write(block[:min(len(block), send-sent)])
			if err != nil {
				return
			}
			sent += k
			if rate > 0 {
				w.(http.Flusher).Flush()
				if sent > burst {
					pace(start, sent-burst, rate)
				}
			}
		}
		if send < n {
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-s.done:
			}
		}
	})
	mux.HandleFunc("/__up", func(w http.ResponseWriter, r *http.Request) {
		if s.upHangs.Load() {
			w.WriteHeader(int(s.upStatus.Load()))
			w.(http.Flusher).Flush()
			// The server does not watch a connection whose request body it has not read, so the
			// client closing it is not heard: the test ends this.
			select {
			case <-r.Context().Done():
			case <-s.done:
			}
			return
		}
		buf := make([]byte, 32<<10)
		start, rate, total := time.Now(), s.upRate.Load(), 0
		for {
			n, err := r.Body.Read(buf)
			total += n
			s.upBytes.Add(int64(n))
			if rate > 0 && n > 0 {
				pace(start, total, rate)
			}
			if err != nil {
				break
			}
		}
		w.WriteHeader(int(s.upStatus.Load()))
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(func() {
		close(s.done)
		s.CloseClientConnections()
		s.Close()
	})
	return s
}

// speedRun runs a prober shortened to about a second and small caps. The soft cap never ends a
// phase here (minWindow is longer than the phase) unless a test tunes it to.
func speedRun(t *testing.T, s *speedServer, p checkparams.Params, tune func(*speedProber)) Result {
	t.Helper()
	p.URL = s.URL
	pr, err := newSpeed(p)
	if err != nil {
		t.Fatal(err)
	}
	pr.phase, pr.warmup, pr.minWindow = 700*time.Millisecond, 150*time.Millisecond, 5*time.Second
	pr.downCap, pr.upCap = 8<<20, 4<<20
	pr.downChunk, pr.upChunk = 2<<20, 256<<10
	if tune != nil {
		tune(pr)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return pr.Run(ctx)
}

// within says whether got is within frac of want.
func within(got, want, frac float64) bool { return got >= want*(1-frac) && got <= want*(1+frac) }

func TestSpeedAboveThePlanIsUp(t *testing.T) {
	s := newSpeedServer(t)
	r := speedRun(t, s, checkparams.Params{PlanDownMbps: 1, PlanUpMbps: 1, MinPercent: 70}, nil)
	if !r.Up || r.Reason != "" {
		t.Fatalf("result: %+v", r)
	}
	if r.DownloadBps <= 1e6 || r.UploadBps <= 1e6 || r.Latency <= 0 {
		t.Errorf("measures: down %v up %v latency %v", r.DownloadBps, r.UploadBps, r.Latency)
	}
}

func TestSpeedBelowThePlanFailsWithTheNumbers(t *testing.T) {
	s := newSpeedServer(t)
	// No loopback is this slow, so a plan this fast cannot be met.
	r := speedRun(t, s, checkparams.Params{PlanDownMbps: 1e9, MinPercent: 70}, nil)
	if r.Up || !strings.HasPrefix(r.Reason, "@speed_down_below|") || !strings.HasSuffix(r.Reason, "|700000000.0|1000000000") {
		t.Fatalf("download: %+v", r)
	}
	if r.DownloadBps == 0 || r.UploadBps == 0 {
		t.Errorf("a failed judgement still keeps the measures: %+v", r)
	}
	r = speedRun(t, s, checkparams.Params{PlanDownMbps: 1, PlanUpMbps: 1e9, MinPercent: 100}, nil)
	if r.Up || !strings.HasPrefix(r.Reason, "@speed_up_below|") || !strings.HasSuffix(r.Reason, "|1000000000.0|1000000000") {
		t.Fatalf("upload: %+v", r)
	}
}

func TestSpeedUploadIsNotJudgedWithoutAnUploadPlan(t *testing.T) {
	s := newSpeedServer(t)
	s.upStatus.Store(http.StatusNotFound)
	r := speedRun(t, s, checkparams.Params{PlanDownMbps: 1, MinPercent: 70}, nil)
	if !r.Up || r.UploadBps != 0 {
		t.Errorf("no upload plan, upload refused: %+v", r)
	}
	r = speedRun(t, s, checkparams.Params{PlanDownMbps: 1, PlanUpMbps: 1, MinPercent: 70}, nil)
	if r.Up || r.Reason != "@speed_http|404" {
		t.Errorf("upload plan, upload refused: %+v", r)
	}
}

func TestSpeedServerErrors(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer bad.Close()
	pr, _ := newSpeed(checkparams.Params{URL: bad.URL, PlanDownMbps: 1})
	if r := pr.Run(context.Background()); r.Up || r.Reason != "@speed_http|503" {
		t.Errorf("status: %+v", r)
	}
	gone := httptest.NewServer(http.NotFoundHandler())
	url := gone.URL
	gone.Close()
	pr, _ = newSpeed(checkparams.Params{URL: url, PlanDownMbps: 1})
	if r := pr.Run(context.Background()); r.Up || r.Reason != "@refused" {
		t.Errorf("refused: %+v", r)
	}
}

// The rate is what arrived after the warm-up over the time after it. The server is paced to 24
// Mbit/s but sends a burst at the start of every request, which is what slow start looks like: with
// the warm-up counted, or the phase for the divisor, the figure is not 24 within 15%.
func TestSpeedDownloadIsMeasuredAfterTheWarmup(t *testing.T) {
	s := newSpeedServer(t)
	s.downRate.Store(24e6 / speedStreams)
	s.downBurst.Store(1 << 20)
	r := speedRun(t, s, checkparams.Params{PlanDownMbps: 1, MinPercent: 70}, func(p *speedProber) {
		p.phase, p.warmup = 2500*time.Millisecond, 500*time.Millisecond // a window of 2 s
		p.downChunk, p.downCap = 64<<20, 1<<30
	})
	if !r.Up || !within(r.DownloadBps, 24e6, 0.15) {
		t.Fatalf("a server paced to 24 Mbit/s read as %.1f: %+v", r.DownloadBps/1e6, r)
	}
}

// The upload rate follows the bytes the body hands over, not whole chunks: 15 Mbit/s over four
// streams of 2 MiB chunks used to read 9.6, because each chunk was counted when it finished.
func TestSpeedUploadRateIsNotQuantizedByChunks(t *testing.T) {
	s := newSpeedServer(t)
	s.upRate.Store(15e6 / speedStreams)
	r := speedRun(t, s, checkparams.Params{PlanDownMbps: 1, PlanUpMbps: 1, MinPercent: 70}, func(p *speedProber) {
		p.phase, p.warmup = 2500*time.Millisecond, 500*time.Millisecond
		// A chunk larger than the socket buffers; and the download ends at once.
		p.upChunk, p.upCap, p.downCap = 64<<20, 1<<30, 1<<20
	})
	if !r.Up || !within(r.UploadBps, 15e6, 0.15) {
		t.Fatalf("an upload paced to 15 Mbit/s read as %.1f: %+v", r.UploadBps/1e6, r)
	}
}

// A cap that ends the phase measures the window it counted: soft once 1 s has been counted after
// the warm-up, here at about 1.5 s, and the rate is still the server's 40 Mbit/s.
func TestSpeedRateOfAPhaseEndedByTheCap(t *testing.T) {
	s := newSpeedServer(t)
	s.downRate.Store(40e6 / speedStreams)
	start := time.Now()
	r := speedRun(t, s, checkparams.Params{PlanDownMbps: 1, MinPercent: 70}, func(p *speedProber) {
		p.phase, p.warmup, p.minWindow = 4*time.Second, 500*time.Millisecond, time.Second
		p.downChunk, p.downCap = 64<<20, 4<<20
		p.upCap = 256 << 10 // the hard cap ends the upload at once
	})
	if !r.Up || !within(r.DownloadBps, 40e6, 0.15) {
		t.Fatalf("a server paced to 40 Mbit/s read as %.1f: %+v", r.DownloadBps/1e6, r)
	}
	if took := time.Since(start); took > 3500*time.Millisecond {
		t.Errorf("took %v: the cap did not end the 4 s phase", took)
	}
}

// Twice the soft cap ends a phase whatever was counted, so a link of any speed moves a bounded
// amount.
func TestSpeedHardCapEndsThePhase(t *testing.T) {
	s := newSpeedServer(t)
	start := time.Now()
	r := speedRun(t, s, checkparams.Params{PlanDownMbps: 1, PlanUpMbps: 1, MinPercent: 70}, func(p *speedProber) {
		p.phase, p.warmup, p.minWindow = 6*time.Second, 2*time.Second, 5*time.Second
		p.downCap, p.upCap = 1<<20, 512<<10
	})
	if !r.Up {
		t.Fatalf("result: %+v", r)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %v for phases of 6 s: the hard cap did not end them", took)
	}
	if got := s.upBytes.Load(); got > 8<<20 {
		t.Errorf("uploaded %d bytes against a hard cap of 1 MiB", got)
	}
}

// A captive portal that answers /__down with a small page, and an upload endpoint that answers
// without taking the body, must not read as a fast link.
func TestSpeedShortAnswersAreNotASpeed(t *testing.T) {
	s := newSpeedServer(t)
	s.downFixed.Store(100 << 10)
	r := speedRun(t, s, checkparams.Params{PlanDownMbps: 1, MinPercent: 70}, nil)
	if r.Up || r.Reason != "@speed_too_little|download" {
		t.Errorf("a 100 KB page for 2 MB asked: %+v", r)
	}
	s.downFixed.Store(0)
	s.upHangs.Store(true)
	big := func(p *speedProber) { p.upChunk = 64 << 20 }
	r = speedRun(t, s, checkparams.Params{PlanDownMbps: 1, PlanUpMbps: 1, MinPercent: 70}, big)
	if r.Up || r.UploadBps != 0 || r.Reason != "@speed_too_little|upload" {
		t.Errorf("an upload answered before it was taken: %+v", r)
	}
	if r = speedRun(t, s, checkparams.Params{PlanDownMbps: 1, MinPercent: 70}, big); !r.Up || r.UploadBps != 0 {
		t.Errorf("same, with no upload plan: %+v", r)
	}
}

func TestSpeedCutWithTooLittleFails(t *testing.T) {
	s := newSpeedServer(t)
	s.downSend.Store(16 << 10) // per stream: 64 KiB in all, then silence
	r := speedRun(t, s, checkparams.Params{PlanDownMbps: 0.001, MinPercent: 70}, nil)
	if r.Up || r.Reason != "@speed_too_little|download" {
		t.Errorf("too little: %+v", r)
	}
	s.downSend.Store(0)
	r = speedRun(t, s, checkparams.Params{PlanDownMbps: 0.001, MinPercent: 70}, nil)
	if r.Up || r.Reason != "@speed_too_little|download" {
		t.Errorf("nothing: %+v", r)
	}
}

// One connection cut dead is not a failed run when the other streams measured enough.
func TestSpeedOneResetIsForgiven(t *testing.T) {
	s := newSpeedServer(t)
	s.downReset.Store(true)
	r := speedRun(t, s, checkparams.Params{PlanDownMbps: 1, MinPercent: 70}, nil)
	if !r.Up || r.DownloadBps <= 0 {
		t.Errorf("one reset: %+v", r)
	}
}

// The check's own timeout ends the run as a timeout, whatever the phases were doing.
func TestSpeedTimeoutOfTheCheck(t *testing.T) {
	s := newSpeedServer(t)
	s.downRate.Store(5e6)
	pr, _ := newSpeed(checkparams.Params{URL: s.URL, PlanDownMbps: 1})
	pr.downCap, pr.downChunk = 1<<30, 64<<20
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if r := pr.Run(ctx); r.Up || r.Reason != "@timeout" {
		t.Errorf("timeout: %+v", r)
	}
}

// Each stream has a connection of its own: HTTP/2 would carry them all on one.
func TestSpeedStreamsUseSeparateConnections(t *testing.T) {
	var conns atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Proto != "HTTP/1.1" {
			t.Errorf("protocol %s", r.Proto)
		}
		if r.URL.Path == "/__up" {
			_, _ = io.Copy(io.Discard, r.Body)
			return
		}
		n, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
		_, _ = w.Write(make([]byte, n))
	}))
	srv.EnableHTTP2 = true
	srv.Config.ConnState = func(_ net.Conn, st http.ConnState) {
		if st == http.StateNew {
			conns.Add(1)
		}
	}
	srv.StartTLS()
	defer srv.Close()
	pr, err := newSpeed(checkparams.Params{URL: srv.URL, PlanDownMbps: 1})
	if err != nil {
		t.Fatal(err)
	}
	tr := pr.client.Transport.(*http.Transport)
	tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	if tr.ForceAttemptHTTP2 || tr.TLSNextProto == nil || !tr.DisableCompression {
		t.Fatalf("transport: h2 %v, next proto %v, compression off %v", tr.ForceAttemptHTTP2, tr.TLSNextProto, tr.DisableCompression)
	}
	pr.phase, pr.warmup, pr.minWindow = 700*time.Millisecond, 100*time.Millisecond, 200*time.Millisecond
	pr.downCap, pr.upCap, pr.downChunk, pr.upChunk = 8<<20, 4<<20, 2<<20, 256<<10
	if r := pr.Run(context.Background()); !r.Up {
		t.Errorf("over TLS: %+v", r)
	}
	if n := conns.Load(); n < speedStreams {
		t.Errorf("%d connections for %d streams", n, speedStreams)
	}
}

func TestSpeedIsBuiltByNew(t *testing.T) {
	c := check{Type: checkparams.TypeSpeed, Params: checkparams.Params{PlanDownMbps: 100}}
	p, err := New(c.Type, c.Params, "", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	sp := p.(*speedProber)
	if sp.base.String() != checkparams.SpeedDefaultURL || sp.minPct != 70 {
		t.Errorf("defaults: %v %v", sp.base, sp.minPct)
	}
}
