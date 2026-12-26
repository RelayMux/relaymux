package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStatusProgressOpenCloseAndBriefUnknown(t *testing.T) {
	var p StatusProgress
	t0 := int64(1700000040)
	if state, opened, closed := p.Step(t0, StatusOutage); state != StatusDegraded || opened || closed {
		t.Fatalf("first outage: state=%s opened=%t closed=%t", state, opened, closed)
	}
	state, opened, closed := p.Step(t0+60, StatusOutage)
	if state != StatusDegraded || !opened || closed || p.FirstAbnormal != t0 || p.LastAbnormal != t0+60 {
		t.Fatalf("second outage: state=%s opened=%t closed=%t progress=%+v", state, opened, closed, p)
	}
	p.Incident = StatusIncident{ID: "inc-1", Component: "model:a", State: StatusOutage, StartsAt: p.FirstAbnormal}

	if _, _, closed := p.Step(t0+120, StatusNormal); closed {
		t.Fatal("closed after 1 normal minute")
	}
	if state, _, closed := p.Step(t0+180, StatusUnknown); state != StatusUnknown || closed {
		t.Fatalf("brief unknown closed early: state=%s closed=%t progress=%+v", state, closed, p)
	}
	if _, _, closed := p.Step(t0+240, StatusNormal); closed {
		t.Fatal("unknown did not break normal streak (1/3)")
	}
	if _, _, closed := p.Step(t0+300, StatusNormal); closed {
		t.Fatal("normal 2/3 closed early")
	}
	if state, _, closed := p.Step(t0+360, StatusNormal); state != StatusNormal || !closed {
		t.Fatalf("normal 3/3 did not close: state=%s closed=%t", state, closed)
	}
	if p.Abnormal != 0 || p.Normal != 0 || p.FirstAbnormal != 0 || p.LastAbnormal != 0 || p.Quiet != 0 || p.CleanLowSample != 0 {
		t.Fatalf("counters not cleared on close: %+v", p)
	}
}

func TestStatusProgressLowSampleCleanRecovery(t *testing.T) {
	t0 := int64(1700000040)
	p := StatusProgress{
		LastMinute:   t0,
		LastAbnormal: t0,
		Incident:     StatusIncident{ID: "inc-low", Component: "model:audio", State: StatusDegraded, StartsAt: t0 - 60},
	}
	clean := StatusObservation{HasCleanSuccess: true}
	for i := 1; i < StatusLowSampleRecoveryMinutes; i++ {
		state, opened, closed := p.StepWithObservation(t0+int64(i)*60, StatusUnknown, clean)
		if state != StatusUnknown || opened || closed {
			t.Fatalf("minute %d closed early: state=%s opened=%t closed=%t progress=%+v", i, state, opened, closed, p)
		}
	}
	// A missed minute resets consecutive CleanLowSample while Quiet continues.
	gapAt := t0 + int64(StatusLowSampleRecoveryMinutes+1)*60
	if _, _, closed := p.StepWithObservation(gapAt, StatusUnknown, clean); closed || p.CleanLowSample != 1 {
		t.Fatalf("gap did not reset CleanLowSample: closed=%t progress=%+v", closed, p)
	}
	// 4 more consecutive clean minutes complete recovery.
	for i := 1; i < StatusLowSampleRecoveryMinutes-1; i++ {
		if _, _, closed := p.StepWithObservation(gapAt+int64(i)*60, StatusUnknown, clean); closed {
			t.Fatalf("post-gap minute %d closed early: %+v", i, p)
		}
	}
	state, opened, closed := p.StepWithObservation(gapAt+int64(StatusLowSampleRecoveryMinutes-1)*60, StatusUnknown, clean)
	if state != StatusUnknown || opened || !closed {
		t.Fatalf("expected clean low-sample close: state=%s opened=%t closed=%t progress=%+v", state, opened, closed, p)
	}
	if p.Quiet != 0 || p.CleanLowSample != 0 || p.LastAbnormal != 0 {
		t.Fatalf("recovery counters not reset: %+v", p)
	}
}

func TestStatusProgressQuietRecoveryAndLowSampleFailure(t *testing.T) {
	t0 := int64(1700000040)
	p := StatusProgress{
		LastMinute:   t0,
		LastAbnormal: t0,
		Incident:     StatusIncident{ID: "inc-quiet", Component: "model:video", State: StatusDegraded, StartsAt: t0 - 60},
	}
	// 25 minutes of silence, then a single low-sample failure resets progress.
	at := t0
	for range 25 {
		at += 60
		if _, _, closed := p.StepWithObservation(at, StatusUnknown, StatusObservation{}); closed {
			t.Fatalf("closed early during silence at %d: %+v", at, p)
		}
	}
	at += 60
	// HasFailure must win even if HasCleanSuccess is also set.
	if _, _, closed := p.StepWithObservation(at, StatusUnknown, StatusObservation{HasFailure: true, HasCleanSuccess: true}); closed {
		t.Fatal("failure closed incident")
	}
	if p.Quiet != 0 || p.CleanLowSample != 0 || p.LastAbnormal != at {
		t.Fatalf("failure did not reset recovery counters and update LastAbnormal: %+v", p)
	}

	// 29 zero-traffic checks must stay open; the 30th closes.
	for i := 1; i < StatusQuietRecoveryMinutes; i++ {
		at += 60
		if _, _, closed := p.StepWithObservation(at, StatusUnknown, StatusObservation{}); closed {
			t.Fatalf("quiet minute %d closed early: %+v", i, p)
		}
	}
	at += 60
	state, opened, closed := p.StepWithObservation(at, StatusUnknown, StatusObservation{})
	if state != StatusUnknown || opened || !closed {
		t.Fatalf("expected quiet close on minute 30: state=%s opened=%t closed=%t progress=%+v", state, opened, closed, p)
	}
	if p.Quiet != 0 || p.CleanLowSample != 0 || p.LastAbnormal != 0 {
		t.Fatalf("counters not cleared after quiet close: %+v", p)
	}
}

func TestStatusProgressLegacySelfHealAndObservationJSON(t *testing.T) {
	legacy := `{"LastMinute":1700000040,"FirstAbnormal":1699999980,"Abnormal":0,"Normal":0,"Incident":{"id":"inc-old","component":"model:legacy","state":"degraded","starts_at":1699999980}}`
	var p StatusProgress
	if err := json.Unmarshal([]byte(legacy), &p); err != nil {
		t.Fatal(err)
	}
	if p.LastAbnormal != 0 || p.Quiet != 0 || p.CleanLowSample != 0 {
		t.Fatalf("unexpected legacy defaults: %+v", p)
	}
	at := p.LastMinute + 60
	if _, _, closed := p.StepWithObservation(at, StatusUnknown, StatusObservation{}); closed {
		t.Fatal("legacy incident closed on first quiet minute")
	}
	if p.LastAbnormal != p.Incident.StartsAt || p.Quiet != 1 {
		t.Fatalf("legacy LastAbnormal not initialized from Incident.StartsAt: %+v", p)
	}
	for i := 1; i < StatusQuietRecoveryMinutes-1; i++ {
		at += 60
		if _, _, closed := p.StepWithObservation(at, StatusUnknown, StatusObservation{}); closed {
			t.Fatalf("legacy quiet minute %d closed early: %+v", i+1, p)
		}
	}
	at += 60
	if state, _, closed := p.StepWithObservation(at, StatusUnknown, StatusObservation{}); state != StatusUnknown || !closed {
		t.Fatalf("legacy incident did not self-heal after 30 quiet checks: state=%s closed=%t progress=%+v", state, closed, p)
	}

	raw, err := json.Marshal(StatusComponent{
		ID:          "model:x",
		Group:       "llm",
		State:       StatusUnknown,
		Observation: StatusObservation{HasFailure: true, HasCleanSuccess: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "Observation") || strings.Contains(string(raw), "HasFailure") || strings.Contains(string(raw), "HasCleanSuccess") {
		t.Fatalf("Observation leaked into public JSON: %s", raw)
	}
}

func TestStatusProgressQuietCombinedWithCleanLowSample(t *testing.T) {
	t0 := int64(1700000040)
	p := StatusProgress{
		LastMinute:   t0,
		LastAbnormal: t0,
		Incident:     StatusIncident{ID: "inc-mix", Component: "model:audio", State: StatusDegraded, StartsAt: t0 - 60},
	}
	at := t0
	for range StatusQuietRecoveryMinutes - 2 {
		at += 60
		if _, _, closed := p.StepWithObservation(at, StatusUnknown, StatusObservation{}); closed {
			t.Fatalf("closed early: %+v", p)
		}
	}
	at += 60
	if _, _, closed := p.StepWithObservation(at, StatusUnknown, StatusObservation{HasCleanSuccess: true}); closed {
		t.Fatalf("closed at quiet=29 clean=1: %+v", p)
	}
	at += 60
	if state, _, closed := p.StepWithObservation(at, StatusUnknown, StatusObservation{HasCleanSuccess: true}); state != StatusUnknown || !closed {
		t.Fatalf("expected close at quiet=30 clean=2: state=%s closed=%t progress=%+v", state, closed, p)
	}
}

func TestStatusProgressNormalBoundaryFlappingAndQuietClose(t *testing.T) {
	t0 := int64(1700000040)
	// (a) Healthy model oscillating around statusMinSamples=10 must close in 5 consecutive healthy minutes.
	p := StatusProgress{
		LastMinute:   t0,
		LastAbnormal: t0,
		Incident:     StatusIncident{ID: "inc-flap", Component: "model:edge", State: StatusDegraded, StartsAt: t0 - 60},
	}
	clean := StatusObservation{HasCleanSuccess: true}
	for i := 1; i < StatusLowSampleRecoveryMinutes; i++ {
		at := t0 + int64(i)*60
		obsState, obs := StatusUnknown, clean
		if i%2 == 0 {
			obsState, obs = StatusNormal, StatusObservation{}
		}
		if _, _, closed := p.StepWithObservation(at, obsState, obs); closed {
			t.Fatalf("minute %d closed early: %+v", i, p)
		}
	}
	state, _, closed := p.StepWithObservation(t0+int64(StatusLowSampleRecoveryMinutes)*60, StatusUnknown, clean)
	if state != StatusUnknown || !closed || p.Quiet != 0 || p.CleanLowSample != 0 || p.Normal != 0 {
		t.Fatalf("oscillating healthy model did not close on minute 5: state=%s closed=%t progress=%+v", state, closed, p)
	}

	// Same oscillation ending on StatusNormal returns StatusNormal and resets counters.
	p2 := StatusProgress{
		LastMinute:   t0,
		LastAbnormal: t0,
		Incident:     StatusIncident{ID: "inc-flap-2", Component: "model:edge", State: StatusDegraded, StartsAt: t0 - 60},
	}
	for i := 1; i < StatusLowSampleRecoveryMinutes; i++ {
		at := t0 + int64(i)*60
		obsState, obs := StatusNormal, StatusObservation{}
		if i%2 == 0 {
			obsState, obs = StatusUnknown, clean
		}
		if _, _, closed := p2.StepWithObservation(at, obsState, obs); closed {
			t.Fatalf("minute %d closed early: %+v", i, p2)
		}
	}
	state, _, closed = p2.StepWithObservation(t0+int64(StatusLowSampleRecoveryMinutes)*60, StatusNormal, StatusObservation{})
	if state != StatusNormal || !closed || p2.Quiet != 0 || p2.CleanLowSample != 0 || p2.Normal != 0 {
		t.Fatalf("oscillating healthy model ending normal did not close on minute 5: state=%s closed=%t progress=%+v", state, closed, p2)
	}

	// (b) 29 silent StatusUnknown minutes followed by 1 StatusNormal minute closes as StatusNormal.
	q := StatusProgress{
		LastMinute:   t0,
		LastAbnormal: t0,
		Incident:     StatusIncident{ID: "inc-quiet-norm", Component: "model:quiet", State: StatusDegraded, StartsAt: t0 - 60},
	}
	at := t0
	for i := range StatusQuietRecoveryMinutes - 1 {
		at += 60
		if _, _, closed := q.StepWithObservation(at, StatusUnknown, StatusObservation{}); closed {
			t.Fatalf("silent minute %d closed early: %+v", i+1, q)
		}
	}
	at += 60
	state, _, closed = q.StepWithObservation(at, StatusNormal, StatusObservation{})
	if state != StatusNormal || !closed || q.Quiet != 0 || q.CleanLowSample != 0 || q.Normal != 0 || q.LastAbnormal != 0 {
		t.Fatalf("29 silent + 1 normal did not close as operational: state=%s closed=%t progress=%+v", state, closed, q)
	}
}
