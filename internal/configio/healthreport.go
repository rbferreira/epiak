// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/rbferreira/epiak/internal/healthreport"
)

// FileHealthReport is the health report and the weekly check-up (spec 044). There is nothing secret
// in it; a channel is named, and must exist in the file or already in Epiak.
type FileHealthReport struct {
	Report  FileReport  `yaml:"report"`
	Checkup FileCheckup `yaml:"checkup"`
}

// FileReport is the schedule and the scope of the report.
type FileReport struct {
	Enabled        bool     `yaml:"enabled"`
	Period         string   `yaml:"period"`                   // daily, weekly or monthly
	Time           string   `yaml:"time"`                     // HH:MM in Epiak's time zone
	Weekday        string   `yaml:"weekday,omitempty"`        // weekly: sunday to saturday
	MonthDay       int      `yaml:"month_day,omitempty"`      // monthly: 1 to 28
	Channel        string   `yaml:"channel,omitempty"`        // a channel's name; none: the page only
	ExcludeHosts   []string `yaml:"exclude_hosts,omitempty"`  // host names left out
	ExcludeLabels  []string `yaml:"exclude_labels,omitempty"` // key=value, hosts carrying it are left out
	IncludeCheckup bool     `yaml:"include_checkup"`          // the check-up is the last section
}

// FileCheckup is the Monday check-up.
type FileCheckup struct {
	Enabled bool   `yaml:"enabled"`
	Time    string `yaml:"time"`
	Channel string `yaml:"channel,omitempty"`
}

var weekdayNames = []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}

func toFileHealthReport(s healthreport.Settings) *FileHealthReport {
	r := s.Report
	out := &FileHealthReport{
		Report: FileReport{Enabled: r.Enabled, Period: r.Period, Time: r.Time, Channel: r.Channel, ExcludeHosts: r.ExcludeHosts,
			ExcludeLabels: r.ExcludeLabels, IncludeCheckup: r.IncludeCheckup},
		Checkup: FileCheckup{Enabled: s.Checkup.Enabled, Time: s.Checkup.Time, Channel: s.Checkup.Channel},
	}
	switch r.Period {
	case healthreport.Weekly:
		out.Report.Weekday = weekdayNames[r.Weekday]
	case healthreport.Monthly:
		out.Report.MonthDay = r.MonthDay
	}
	if len(out.Report.ExcludeHosts) == 0 {
		out.Report.ExcludeHosts = nil
	}
	if len(out.Report.ExcludeLabels) == 0 {
		out.Report.ExcludeLabels = nil
	}
	return out
}

// settings reads the file as settings: what the file leaves out is what a new installation has.
func (f *FileHealthReport) settings() (healthreport.Settings, error) {
	s := healthreport.Default()
	r := f.Report
	if r.Period != "" {
		s.Report.Period = r.Period
	}
	if r.Time != "" {
		s.Report.Time = r.Time
	}
	if r.Weekday != "" {
		i := slices.Index(weekdayNames, r.Weekday)
		if i < 0 {
			return s, fmt.Errorf("health_report.report.weekday must be one of %v", weekdayNames)
		}
		s.Report.Weekday = i
	}
	if r.MonthDay != 0 {
		s.Report.MonthDay = r.MonthDay
	}
	s.Report.Enabled, s.Report.Channel, s.Report.IncludeCheckup = r.Enabled, r.Channel, r.IncludeCheckup
	s.Report.ExcludeHosts, s.Report.ExcludeLabels = r.ExcludeHosts, r.ExcludeLabels
	s.Checkup.Enabled, s.Checkup.Channel = f.Checkup.Enabled, f.Checkup.Channel
	if f.Checkup.Time != "" {
		s.Checkup.Time = f.Checkup.Time
	}
	return s, nil
}

// isDefault says the settings are what a new installation has, which the file then leaves out.
func isDefaultHealthReport(s healthreport.Settings) bool {
	d := healthreport.Default()
	s.Version, d.Version = 0, 0
	return reflect.DeepEqual(s, d)
}

func (s *Service) currentHealthReport(ctx context.Context, f *File) error {
	if s.HealthReport == nil {
		return nil
	}
	v, err := s.HealthReport.Get(ctx)
	if err != nil {
		return err
	}
	if !isDefaultHealthReport(v) {
		f.HealthReport = toFileHealthReport(v)
	}
	return nil
}

// planHealthReport sets the settings as the file has them; with removeMissing, a file without the
// section puts them back to off. It runs after the channels are planned: a channel the file creates
// is there, in the same transaction, when the settings name it.
func (s *Service) planHealthReport(ctx context.Context, in, cur *File, p *plan, removeMissing bool) error {
	if s.HealthReport == nil {
		if in.HealthReport != nil {
			return fmt.Errorf("%w: this server does not take health report settings", ErrBadFile)
		}
		return nil
	}
	stored, err := s.HealthReport.Get(ctx)
	if err != nil {
		return err
	}
	p.versions["health_report"] = stored.Version
	var want healthreport.Settings
	switch {
	case in.HealthReport != nil:
		if want, err = in.HealthReport.settings(); err != nil {
			return fmt.Errorf("%w: %w", ErrValidation, err)
		}
	case removeMissing:
		want = healthreport.Default()
	default:
		return nil
	}
	check := want
	if err := check.Validate(); err != nil {
		var fe *healthreport.FieldError
		if errors.As(err, &fe) {
			return fmt.Errorf("%w: health_report: %w", ErrValidation, err)
		}
		return err
	}
	next := toFileHealthReport(check)
	prev := toFileHealthReport(stored)
	fields := diffAny(prev.Report, next.Report, false)
	for _, f := range diffAny(prev.Checkup, next.Checkup, false) {
		fields = append(fields, "checkup."+f)
	}
	if len(fields) == 0 {
		return nil
	}
	p.diff.Changed = append(p.diff.Changed, Change{Kind: "health_report", Name: "health report", Fields: fields})
	version := stored.Version
	p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
		return s.HealthReport.PutTx(ctx, tx, want, version, "config.import")
	})
	return nil
}
