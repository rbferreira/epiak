// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"errors"
	"math"
	"testing"
)

func TestSpeedCheckDefaults(t *testing.T) {
	s := newStore(t)
	c, err := s.CreateCheck(ctx, Check{Name: "isp1", Type: TypeSpeed, Enabled: true, Params: Params{PlanDownMbps: 500, Address: "x", Port: 9}}, "")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Params
	if c.IntervalS != 21600 || c.TimeoutS != 40 || p.URL != "https://speed.cloudflare.com" || p.MinPercent != 70 ||
		p.PlanDownMbps != 500 || p.PlanUpMbps != 0 || p.Address != "" || p.Port != 0 {
		t.Errorf("defaults: %+v", c)
	}
	// Run by the server with no address of its own: it must not borrow a host's.
	en, _ := s.Enabled(ctx)
	for _, r := range en {
		if r.ID == c.ID && r.Params.Address != "" {
			t.Errorf("speed check ready to run carries an address: %q", r.Params.Address)
		}
	}
}

func TestSpeedCheckBounds(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "web1")
	ok := Params{PlanDownMbps: 100}
	type bad struct {
		c     Check
		field string
		min   int64
		max   int64
	}
	for i, tc := range []bad{
		{Check{Name: "x", Type: TypeSpeed, IntervalS: 599, Params: ok}, "interval_s", 600, 86400},
		{Check{Name: "x", Type: TypeSpeed, IntervalS: 86401, Params: ok}, "interval_s", 600, 86400},
		{Check{Name: "x", Type: TypeSpeed, IntervalS: 3600, TimeoutS: 121, Params: ok}, "timeout_s", 20, 120},
		{Check{Name: "x", Type: TypeSpeed, IntervalS: 600, TimeoutS: 601, Params: ok}, "timeout_s", 20, 120},
		{Check{Name: "x", Type: TypeSpeed, IntervalS: 600, TimeoutS: 19, Params: ok}, "timeout_s", 20, 120},
		{Check{Name: "x", Type: TypeSpeed, Params: Params{PlanDownMbps: 0.5}}, "params.plan_down_mbps", 1, 1000000},
		{Check{Name: "x", Type: TypeSpeed, Params: Params{PlanDownMbps: math.NaN()}}, "params.plan_down_mbps", 1, 1000000},
		{Check{Name: "x", Type: TypeSpeed, Params: Params{PlanDownMbps: 100, PlanUpMbps: math.NaN()}}, "params.plan_up_mbps", 0, 1000000},
		{Check{Name: "x", Type: TypeSpeed}, "params.plan_down_mbps", 1, 1000000},
		{Check{Name: "x", Type: TypeSpeed, Params: Params{PlanDownMbps: 1, PlanUpMbps: -1}}, "params.plan_up_mbps", 0, 1000000},
		{Check{Name: "x", Type: TypeSpeed, Params: Params{PlanDownMbps: 1, MinPercent: 101}}, "params.min_percent", 1, 100},
		{Check{Name: "x", Type: TypeSpeed, Params: Params{PlanDownMbps: 1, URL: "http://speed.example.com"}}, "params.url", 0, 0},
		{Check{Name: "x", Type: TypeSpeed, Params: Params{PlanDownMbps: 1, URL: "https://u:p@speed.example.com"}}, "params.url", 0, 0},
		{Check{Host: "web1", Name: "x", Type: TypePing, IntervalS: 7200}, "interval_s", 10, 3600},
	} {
		_, err := s.CreateCheck(ctx, tc.c, "")
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != tc.field {
			t.Errorf("case %d: %v", i, err)
			continue
		}
		if tc.max != 0 && (fe.Params["min"] != tc.min || fe.Params["max"] != tc.max) {
			t.Errorf("case %d: params %v, want min %d max %d", i, fe.Params, tc.min, tc.max)
		}
	}
	good, err := s.CreateCheck(ctx, Check{Name: "ok", Type: TypeSpeed, IntervalS: 86400, TimeoutS: 120,
		Params: Params{PlanDownMbps: 940.5, PlanUpMbps: 470, MinPercent: 100, URL: "https://speed.example.com"}}, "")
	if err != nil || good.IntervalS != 86400 || good.Params.PlanDownMbps != 940.5 || good.Params.MinPercent != 100 {
		t.Errorf("valid: %+v %v", good, err)
	}
}
