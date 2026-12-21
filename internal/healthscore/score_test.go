// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package healthscore

import (
	"fmt"
	"slices"
	"testing"
)

func f(x float64) *float64 { return &x }

func sum(ls []Loss) int {
	n := 0
	for _, l := range ls {
		n += l.Points
	}
	return n
}

func TestOf(t *testing.T) {
	for _, c := range []struct {
		name  string
		in    Input
		score int // -1: no score
		kinds []string
		pts   []int
	}{
		{"nothing known costs nothing", Input{State: "up"}, 100, nil, nil},
		{"down now is zero", Input{State: "down", AvailabilityPct: f(99)}, 0, []string{"down"}, []int{100}},
		{"impacted is down", Input{State: "impacted"}, 0, []string{"down"}, []int{100}},
		{"maintenance has none", Input{State: "maintenance"}, -1, nil, nil},
		{"restarting has none", Input{State: "restarting"}, -1, nil, nil}, // spec 116: left out as in maintenance
		{"disabled has none", Input{State: "disabled"}, -1, nil, nil},
		{"no state yet has none", Input{State: "unknown"}, -1, nil, nil},
		{"full availability", Input{State: "up", AvailabilityPct: f(100)}, 100, nil, nil},
		{"98.1% of 24 h loses 19 of 50", Input{State: "up", AvailabilityPct: f(98.1)}, 81, []string{"availability"}, []int{19}},
		{"95% loses the whole 50", Input{State: "up", AvailabilityPct: f(95)}, 50, []string{"availability"}, []int{50}},
		{"below 95% does not lose more", Input{State: "up", AvailabilityPct: f(40)}, 50, []string{"availability"}, []int{50}},
		{"latency at 1.5x costs nothing", Input{State: "up", LatencyNowS: f(0.015), LatencyUsualS: f(0.010)}, 100, nil, nil},
		{"latency at 3x loses 12", Input{State: "up", LatencyNowS: f(0.030), LatencyUsualS: f(0.010)}, 88, []string{"latency"}, []int{12}},
		{"latency at 4x loses the whole 20", Input{State: "up", LatencyNowS: f(0.040), LatencyUsualS: f(0.010)}, 80, []string{"latency"}, []int{20}},
		{"latency at 40x does not lose more", Input{State: "up", LatencyNowS: f(0.4), LatencyUsualS: f(0.010)}, 80, []string{"latency"}, []int{20}},
		{"a usual under 5 ms is read as 5 ms", Input{State: "up", LatencyNowS: f(0.0008), LatencyUsualS: f(0.0002)}, 100, nil, nil},
		{"latency needs both figures", Input{State: "up", LatencyNowS: f(5)}, 100, nil, nil},
		{"85 C costs nothing", Input{State: "up", TempC: f(85)}, 100, nil, nil},
		{"90 C loses 10", Input{State: "up", TempC: f(90)}, 90, []string{"temperature"}, []int{10}},
		{"95 C and above loses the whole 20", Input{State: "up", TempC: f(99)}, 80, []string{"temperature"}, []int{20}},
		{"losses add up", Input{State: "up", AvailabilityPct: f(98.1), LatencyNowS: f(0.030), LatencyUsualS: f(0.010), TempC: f(92)},
			100 - 19 - 12 - 14, []string{"availability", "latency", "temperature"}, []int{19, 12, 14}},
		{"everything at its worst", Input{State: "up", AvailabilityPct: f(10), LatencyNowS: f(1), LatencyUsualS: f(0.01), TempC: f(120)},
			10, []string{"availability", "latency", "temperature"}, []int{50, 20, 20}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := Of(c.in)
			if c.score < 0 {
				if s.Score != nil || s.Excluded == "" {
					t.Fatalf("want no score with a reason, got %+v", s)
				}
				return
			}
			if s.Score == nil || *s.Score != c.score {
				t.Fatalf("score = %v, want %d (%+v)", s.Score, c.score, s.Losses)
			}
			if len(s.Losses) != len(c.kinds) {
				t.Fatalf("losses = %+v, want %v", s.Losses, c.kinds)
			}
			for i, l := range s.Losses {
				if l.Kind != c.kinds[i] || l.Points != c.pts[i] {
					t.Errorf("loss %d = %s %d, want %s %d", i, l.Kind, l.Points, c.kinds[i], c.pts[i])
				}
			}
			if s.Excluded != "" {
				t.Errorf("excluded = %q", s.Excluded)
			}
			if *s.Score != 0 && *s.Score != 100-sum(s.Losses) {
				t.Errorf("score %d is not 100 - losses %d", *s.Score, sum(s.Losses))
			}
		})
	}
}

// The figure of a loss travels with it, so the screen can say where the points came from.
func TestLossCarriesItsFigure(t *testing.T) {
	s := Of(Input{State: "up", LatencyNowS: f(0.030), LatencyUsualS: f(0.010)})
	l := s.Losses[0]
	if *l.Value != 0.030 || *l.Usual != 0.010 || int(*l.Ratio*10+0.5) != 30 || l.Floor {
		t.Errorf("loss = %+v", l)
	}
}

// The ratio is taken against the usual or 5 ms, whichever is larger, and the loss shows the figure it
// used: 4 ms against a usual of 0.8 ms is 0.8 times 5 ms, not 5 times 0.8 ms.
func TestLatencyShowsTheFloorItUsed(t *testing.T) {
	s := Of(Input{State: "up", LatencyNowS: f(0.030), LatencyUsualS: f(0.0008)})
	l := s.Losses[0]
	if *l.Usual != LatencyFloorS || !l.Floor || int(*l.Ratio+0.5) != 6 || l.Points != 20 {
		t.Errorf("loss = %+v ratio %v", l, *l.Ratio)
	}
	if *l.Ratio != *l.Value / *l.Usual {
		t.Errorf("the ratio shown is not value over usual: %+v", l)
	}
}

func hs(host, sev string, in Input) HostScore {
	return HostScore{Host: host, Severity: sev, Weight: SeverityWeight(sev), Score: Of(in)}
}

func TestCombine(t *testing.T) {
	hosts := []HostScore{
		hs("core", "critical", Input{State: "down"}),                             // 0, weight 4
		hs("web", "high", Input{State: "up", AvailabilityPct: f(95)}),            // 50, weight 3
		hs("nas", "medium", Input{State: "up", TempC: f(90)}),                    // 90, weight 2
		hs("cam", "info", Input{State: "up"}),                                    // 100, weight 1
		hs("lab", "critical", Input{State: "maintenance"}),                       // left out
		hs("old", "critical", Input{State: "disabled"}),                          // left out
		hs("bare", "", Input{State: "up", AvailabilityPct: f(99), TempC: f(80)}), // 90, weight 2
	}
	n := Combine(hosts)
	// (4*0 + 3*50 + 2*90 + 1*100 + 2*90) / (4+3+2+1+2) = 610 / 12 = 50.8, floored
	if n.Score == nil || *n.Score != 50 {
		t.Fatalf("score = %v", n.Score)
	}
	if n.Scored != 5 || n.Excluded != 2 || n.TotalWeight != 12 {
		t.Errorf("counts = %+v", n)
	}
	// nas and bare cost the same (2*10/12); the order between them is by name.
	if len(n.Worst) != 3 || n.Worst[0].Host != "core" || n.Worst[1].Host != "web" || n.Worst[2].Host != "bare" {
		t.Fatalf("worst = %+v", n.Worst)
	}
	// core cost 4*100/12 = 33.3, web 3*50/12 = 12.5, bare 2*10/12 = 1.7
	if n.Worst[0].Lost != 33.3 || n.Worst[1].Lost != 12.5 || n.Worst[2].Lost != 1.7 {
		t.Errorf("lost = %v %v %v", n.Worst[0].Lost, n.Worst[1].Lost, n.Worst[2].Lost)
	}
	if n.Worst[0].Top.Kind != KindDown || n.Worst[1].Top.Kind != KindAvailability {
		t.Errorf("top = %+v %+v", n.Worst[0].Top, n.Worst[1].Top)
	}
}

// A network with a host losing points is never "100": 99.6 is 99. And a host whose share is too
// small to write ("−0") is not listed.
func TestCombineNeverRoundsUpToAHundred(t *testing.T) {
	hosts := []HostScore{hs("big", "critical", Input{State: "up", AvailabilityPct: f(99.9)})} // loses 1 (rounded)
	for _, h := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q", "r", "s", "t"} {
		hosts = append(hosts, hs(h, "critical", Input{State: "up"}))
	}
	hosts = append(hosts, hs("one", "info", Input{State: "up", AvailabilityPct: f(99.9)}))
	n := Combine(hosts)
	if *n.Score != 99 {
		t.Fatalf("score = %d, want 99", *n.Score)
	}
	if len(n.Worst) == 0 {
		t.Error("a network below 100 names nobody")
	}
	for _, c := range n.Worst {
		if c.Lost == 0 {
			t.Errorf("a contributor of 0 is listed: %+v", c)
		}
	}
	// 1000 hosts of the same weight, one losing 1: the network floors to 99 and its share, 0.001, is still named.
	many := []HostScore{hs("x", "info", Input{State: "up", AvailabilityPct: f(99.9)})}
	for i := 0; i < 999; i++ {
		many = append(many, hs("h", "info", Input{State: "up"}))
	}
	n = Combine(many)
	if *n.Score != 99 || len(n.Worst) != 1 || n.Worst[0].Host != "x" || n.Worst[0].Lost != 0.001 {
		t.Errorf("network = %d, worst = %+v", *n.Score, n.Worst)
	}
}

func TestCombineWithNobodyScored(t *testing.T) {
	n := Combine([]HostScore{hs("a", "critical", Input{State: "maintenance"})})
	if n.Score != nil || n.Excluded != 1 || n.Worst == nil || len(n.Worst) != 0 {
		t.Errorf("network = %+v", n)
	}
	n = Combine(nil)
	if n.Score != nil {
		t.Errorf("empty network scored %v", *n.Score)
	}
}

func TestAHealthyNetworkNamesNobody(t *testing.T) {
	n := Combine([]HostScore{hs("a", "critical", Input{State: "up"}), hs("b", "high", Input{State: "up"})})
	if *n.Score != 100 || len(n.Worst) != 0 {
		t.Errorf("network = %+v", n)
	}
}

func TestSeverityWeight(t *testing.T) {
	want := map[string]int{"critical": 4, "high": 3, "medium": 2, "": 2, "info": 1}
	for s, w := range want {
		if SeverityWeight(s) != w {
			t.Errorf("%q = %d, want %d", s, SeverityWeight(s), w)
		}
	}
}

// Spec 100 (#328): a host with open problems does not read 100. Each open incident on a host that
// answers costs points by severity; what is only noted, info, the host's own outage and planned work
// cost nothing, and a host that answers never goes below 1.
func TestOpenIncidentsCost(t *testing.T) {
	inc := func(id int64, sev string) Incident {
		return Incident{ID: id, Severity: sev, Title: "problem " + sev}
	}
	noted := Incident{ID: 7, Severity: "high", Title: "blog on docker1 was updated to a new image", Noted: true}
	own := Incident{ID: 8, Severity: "critical", Title: "web1", Own: true}
	planned := Incident{ID: 9, Severity: "critical", Title: "The http check failed on web1", Planned: true}
	for _, c := range []struct {
		name  string
		in    Input
		score int // -1: no score
		ids   []int64
		pts   []int
	}{
		{"critical costs 30", Input{State: "up", Incidents: []Incident{inc(1, "critical")}}, 70, []int64{1}, []int{30}},
		{"high costs 20", Input{State: "up", Incidents: []Incident{inc(1, "high")}}, 80, []int64{1}, []int{20}},
		{"medium costs 10", Input{State: "up", Incidents: []Incident{inc(1, "medium")}}, 90, []int64{1}, []int{10}},
		{"info costs nothing", Input{State: "up", Incidents: []Incident{inc(1, "info")}}, 100, nil, nil},
		{"something noted costs nothing", Input{State: "up", Incidents: []Incident{noted}}, 100, nil, nil},
		{"the host's own outage is in its availability, not counted twice",
			Input{State: "up", AvailabilityPct: f(98.1), Incidents: []Incident{own}}, 81, nil, nil},
		{"an object in maintenance costs nothing", Input{State: "up", Incidents: []Incident{planned}}, 100, nil, nil},
		{"most severe first, then oldest", Input{State: "up", Incidents: []Incident{inc(5, "medium"), inc(4, "critical"), inc(2, "medium"), noted}},
			50, []int64{4, 2, 5}, []int{30, 10, 10}},
		{"with availability, latency and temperature", Input{State: "up", AvailabilityPct: f(98.1), TempC: f(90), Incidents: []Incident{inc(3, "high")}},
			51, []int64{3}, []int{20}},
		{"a host that answers never goes below 1; one left with nothing is not listed",
			Input{State: "up", AvailabilityPct: f(95), TempC: f(95), Incidents: []Incident{inc(1, "critical"), inc(2, "critical"), inc(3, "medium")}},
			1, []int64{1}, []int{29}},
		{"many problems stop at 1", Input{State: "up", Incidents: []Incident{inc(1, "critical"), inc(2, "critical"), inc(3, "critical"), inc(4, "critical")}},
			1, []int64{1, 2, 3, 4}, []int{30, 30, 30, 9}},
		{"down stays 0 with one line", Input{State: "down", Incidents: []Incident{inc(1, "critical")}}, 0, nil, nil},
		{"affected stays 0 with one line", Input{State: "impacted", Incidents: []Incident{inc(1, "critical")}}, 0, nil, nil},
		{"maintenance has no score", Input{State: "maintenance", Incidents: []Incident{inc(1, "critical")}}, -1, nil, nil},
		{"disabled has no score", Input{State: "disabled", Incidents: []Incident{inc(1, "critical")}}, -1, nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := Of(c.in)
			if c.score < 0 {
				if s.Score != nil || s.Excluded == "" {
					t.Fatalf("want no score with a reason, got %+v", s)
				}
				return
			}
			if s.Score == nil || *s.Score != c.score {
				t.Fatalf("score = %v, want %d (%+v)", s.Score, c.score, s.Losses)
			}
			var ids []int64
			var pts []int
			for _, l := range s.Losses {
				if l.Kind != KindIncident {
					continue
				}
				if l.Incident == nil || l.Title == "" || l.Severity == "" {
					t.Errorf("an incident's loss names it: %+v", l)
					continue
				}
				ids, pts = append(ids, *l.Incident), append(pts, l.Points)
			}
			if fmt.Sprint(ids) != fmt.Sprint(c.ids) || fmt.Sprint(pts) != fmt.Sprint(c.pts) {
				t.Errorf("incidents %v costing %v, want %v costing %v", ids, pts, c.ids, c.pts)
			}
			if *s.Score == 0 {
				if len(s.Losses) != 1 || s.Losses[0].Kind != KindDown {
					t.Errorf("down: %+v", s.Losses)
				}
			} else if *s.Score != 100-sum(s.Losses) {
				t.Errorf("score %d is not 100 - losses %d", *s.Score, sum(s.Losses))
			}
			want := c.ids
			slices.Sort(want)
			if fmt.Sprint(s.Counted()) != fmt.Sprint(append([]int64{}, want...)) {
				t.Errorf("counted = %v, want %v", s.Counted(), want)
			}
		})
	}
}

// The network follows from the hosts: a host at 100 with a problem open now costs it.
func TestNetworkPaysForOpenIncidents(t *testing.T) {
	score := func(host string, in Input) HostScore {
		return HostScore{Host: host, Weight: 2, Score: Of(in)}
	}
	n := Combine([]HostScore{
		score("docker1", Input{State: "up", Incidents: []Incident{{ID: 18, Severity: "high", Title: "The container ddns-updater vanished from docker1"}}}),
		score("web1", Input{State: "up"}),
	})
	if n.Score == nil || *n.Score != 90 || len(n.Worst) != 1 || n.Worst[0].Host != "docker1" || n.Worst[0].Top == nil ||
		n.Worst[0].Top.Kind != KindIncident || n.Worst[0].Top.Title == "" || n.Worst[0].Lost != 10 {
		t.Errorf("network: %+v %+v", n, n.Worst)
	}
}
