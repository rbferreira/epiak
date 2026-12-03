// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"database/sql"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// scanStall is how long a scan may report nothing before the server gives up on it. A variable so
// that tests can shorten it.
var scanStall = agentproto.ScanStallAfter

// Codes of a scan that could not finish, in the report RunScan returns. The UI words them.
const (
	scanOffline      = "@scan_agent_offline"
	scanDisconnected = "@scan_agent_disconnected"
	scanNoProgress   = "@scan_no_progress"
	scanBusy         = "@scan_busy"
)

// scanWait is the scan the server waits for from a host's agent: the reports of that scan come to
// its channel.
type scanWait struct {
	id      int64
	reports chan agentproto.ScanReport
}

// CanScan reports whether the host's agent is connected and announced it can scan (spec 070).
func (s *Service) CanScan(host string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.streams[host]
	return st != nil && st.scan
}

// CanExclude reports whether the host's agent is connected and reads the list of addresses that are
// never scanned (spec 106).
func (s *Service) CanExclude(host string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.streams[host]
	return st != nil && st.scan && st.scanExclude
}

// setCanScan remembers whether the host's agent announced it can scan, so that an agent that is
// offline is still known to be able to (or not). Written when the agent connects.
func (s *Service) setCanScan(ctx context.Context, host string, can bool) {
	err := s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE agents SET can_scan = ? WHERE host_id = (SELECT id FROM hosts WHERE name = ?) AND can_scan <> ?`, can, host, can)
		return err
	})
	if err != nil {
		s.cfg.Log.WarnContext(ctx, "remembering that the agent can scan failed", "host", host, "err", err)
	}
}

// CancelScan asks the host's agent to stop the scan with this id. It is false when the agent is not
// connected or does not know the request (it announced no FeatureScanExclude).
func (s *Service) CancelScan(host string, id int64) bool {
	if !s.CanExclude(host) {
		return false
	}
	return s.Send(host, agentproto.Request{Type: agentproto.TypeScanCancel, Scan: &agentproto.ScanJob{ID: id}}) == nil
}

// RunScan asks the host's agent to scan the job's range and waits for its final report, passing
// progress along. Everything that stops a scan from finishing (the agent is not connected or did not
// announce the feature, it disconnected, or it stopped reporting) comes back as a report in the
// failed state with a coded Error, so the caller stores it as the scan's outcome; the error is only
// for ctx. One scan at a time for a host: another is refused as busy.
func (s *Service) RunScan(ctx context.Context, host string, job agentproto.ScanJob, progress func(done, total int)) (agentproto.ScanReport, error) {
	failed := func(code string) (agentproto.ScanReport, error) {
		return agentproto.ScanReport{ID: job.ID, State: agentproto.ScanFailed, Error: code}, nil
	}
	s.mu.Lock()
	st := s.streams[host]
	if st == nil || !st.scan {
		s.mu.Unlock()
		return failed(scanOffline)
	}
	if s.scans[host] != nil {
		s.mu.Unlock()
		return failed(scanBusy)
	}
	w := &scanWait{id: job.ID, reports: make(chan agentproto.ScanReport, 64)}
	s.scans[host] = w
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.scans[host] == w {
			delete(s.scans, host)
		}
		s.mu.Unlock()
	}()
	if err := s.Send(host, agentproto.Request{Type: agentproto.TypeScan, Scan: &job}); err != nil {
		return failed(scanOffline)
	}
	stall := time.NewTimer(scanStall)
	defer stall.Stop()
	for {
		select {
		case rep := <-w.reports:
			if !stall.Stop() {
				select {
				case <-stall.C:
				default:
				}
			}
			stall.Reset(scanStall)
			if rep.State == agentproto.ScanRunning {
				if progress != nil {
					progress(rep.Done, rep.Total)
				}
				continue
			}
			return rep, nil
		case <-st.done:
			return failed(scanDisconnected)
		case <-stall.C:
			return failed(scanNoProgress)
		case <-ctx.Done():
			return agentproto.ScanReport{}, ctx.Err()
		}
	}
}

// scanReport hands an agent's report to the scan waiting for it. A report nobody waits for (the
// server restarted, or the scan was given up on) is dropped, and so is one of another scan.
func (s *Service) scanReport(host string, rep agentproto.ScanReport) {
	s.mu.Lock()
	w := s.scans[host]
	s.mu.Unlock()
	if w == nil || w.id != rep.ID {
		return
	}
	for {
		select {
		case w.reports <- rep:
			return
		default:
		}
		if rep.State == agentproto.ScanRunning {
			return // progress is only worth sending when there is room
		}
		select {
		case <-w.reports: // the final report must get through: make room by dropping the oldest progress
		default:
		}
	}
}

// recordScan routes the scan part of an agent's results.
func (s *Service) recordScan(host string, res agentproto.Results) {
	if res.Scan == nil {
		return
	}
	rep := *res.Scan
	if len(rep.Devices) > agentproto.ScanMaxDevices {
		rep.Devices = rep.Devices[:agentproto.ScanMaxDevices]
	}
	s.scanReport(host, rep)
}
