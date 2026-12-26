package domain

const (
	StatusUnknown                  = "unknown"
	StatusNormal                   = "operational"
	StatusDegraded                 = "degraded"
	StatusOutage                   = "outage"
	StatusMaintained               = "maintenance"
	StatusBucketSecs               = 3 * 60 * 60
	StatusBucketSize               = 56
	StatusPolicy                   = "m18-v1"
	StatusLowSampleRecoveryMinutes = 5
	StatusQuietRecoveryMinutes     = 30
)

type StatusMetrics struct {
	FirstTokenMS *int64   `json:"first_token_p50_ms,omitempty"`
	OutputTPS    *float64 `json:"output_p50_tps,omitempty"`
	CompletionMS *int64   `json:"completion_p50_ms,omitempty"`
}

type StatusBucket struct {
	StartsAt       int64    `json:"starts_at"`
	State          string   `json:"state"`
	CoveredMinutes int      `json:"covered_minutes"`
	ImpactMinutes  int      `json:"impact_minutes"`
	EventIDs       []string `json:"event_ids,omitempty"`
}

// StatusObservation carries per-minute low-sample diagnostics into the incident
// state machine without altering the serialized public snapshot contract.
type StatusObservation struct {
	HasFailure      bool
	HasCleanSuccess bool
}

type StatusComponent struct {
	ID          string            `json:"id"`
	Name        string            `json:"name,omitempty"`
	Group       string            `json:"group"`
	State       string            `json:"state"`
	Metrics     StatusMetrics     `json:"metrics"`
	Buckets     []StatusBucket    `json:"buckets"`
	Observation StatusObservation `json:"-"`
}

type StatusIncident struct {
	ID        string `json:"id"`
	Component string `json:"component"`
	State     string `json:"state"`
	StartsAt  int64  `json:"starts_at"`
	EndsAt    int64  `json:"ends_at,omitempty"`
}

type StatusMaintenance struct {
	ID        string `json:"id"`
	Component string `json:"component"`
	StartsAt  int64  `json:"starts_at"`
	EndsAt    int64  `json:"ends_at"`
	Message   string `json:"message"`
}

type StatusSnapshot struct {
	Policy      string              `json:"policy,omitempty"`
	Version     int                 `json:"v"`
	CheckedAt   int64               `json:"checked_at"`
	GeneratedAt int64               `json:"generated_at"`
	Summary     string              `json:"status"`
	Stale       bool                `json:"stale"`
	Components  []StatusComponent   `json:"components"`
	Incidents   []StatusIncident    `json:"incidents"`
	Maintenance []StatusMaintenance `json:"maintenance,omitempty"`
}

func StatusEmptyBuckets(minute int64) []StatusBucket {
	last := minute / StatusBucketSecs * StatusBucketSecs
	out := make([]StatusBucket, StatusBucketSize)
	for i := range out {
		out[i] = StatusBucket{State: StatusUnknown, StartsAt: last - int64(StatusBucketSize-1-i)*StatusBucketSecs}
	}
	return out
}

func StatusRank(state string) int {
	switch state {
	case StatusOutage:
		return 4
	case StatusDegraded:
		return 3
	case StatusMaintained:
		return 2
	case StatusNormal:
		return 1
	}
	return 0
}

type StatusProgress struct {
	LastMinute     int64
	FirstAbnormal  int64
	LastAbnormal   int64
	Abnormal       int
	Normal         int
	Quiet          int
	CleanLowSample int
	Incident       StatusIncident
}

func (p *StatusProgress) resetRecoveryState() {
	p.Abnormal, p.Normal, p.FirstAbnormal = 0, 0, 0
	p.LastAbnormal, p.Quiet, p.CleanLowSample = 0, 0, 0
}

// Step confirms failures and recoveries using consecutive covered windows.
// Gaps break the streak and leave any open incident intact.
func (p *StatusProgress) Step(at int64, observed string) (state string, opened, closed bool) {
	return p.StepWithObservation(at, observed, StatusObservation{})
}

// StepWithObservation advances the incident state machine using both the
// high-confidence status and low-sample observations so quiet or lightly used
// components do not lock global status into degraded indefinitely.
func (p *StatusProgress) StepWithObservation(at int64, observed string, obs StatusObservation) (state string, opened, closed bool) {
	consecutive := p.LastMinute == at-60
	if !consecutive || observed == StatusUnknown || observed == StatusMaintained {
		p.Abnormal, p.Normal, p.FirstAbnormal = 0, 0, 0
	}
	if !consecutive {
		p.CleanLowSample = 0
	}
	p.LastMinute = at
	switch observed {
	case StatusDegraded, StatusOutage:
		p.Normal, p.Quiet, p.CleanLowSample = 0, 0, 0
		p.LastAbnormal = at
		if p.Abnormal == 0 {
			p.FirstAbnormal = at
		}
		p.Abnormal++
		if p.Incident.ID != "" {
			return observed, false, false
		}
		return StatusDegraded, p.Abnormal == 2, false
	case StatusNormal:
		p.Abnormal, p.FirstAbnormal = 0, 0
		if p.Incident.ID != "" {
			p.Normal++
			p.CleanLowSample++
			p.Quiet++
			if p.Normal == 3 || p.CleanLowSample >= StatusLowSampleRecoveryMinutes || p.Quiet >= StatusQuietRecoveryMinutes {
				p.resetRecoveryState()
				return StatusNormal, false, true
			}
			return p.Incident.State, false, false
		}
		p.resetRecoveryState()
	case StatusUnknown:
		if p.Incident.ID != "" {
			if p.LastAbnormal == 0 && p.Incident.StartsAt > 0 {
				p.LastAbnormal = p.Incident.StartsAt
			}
			if obs.HasFailure {
				p.Quiet, p.CleanLowSample = 0, 0
				p.LastAbnormal = at
				return observed, false, false
			}
			if obs.HasCleanSuccess {
				p.CleanLowSample++
				p.Quiet++
				if p.CleanLowSample >= StatusLowSampleRecoveryMinutes || p.Quiet >= StatusQuietRecoveryMinutes {
					p.resetRecoveryState()
					return observed, false, true
				}
				return observed, false, false
			}
			p.CleanLowSample = 0
			p.Quiet++
			if p.Quiet >= StatusQuietRecoveryMinutes {
				p.resetRecoveryState()
				return observed, false, true
			}
			return observed, false, false
		}
		p.resetRecoveryState()
	case StatusMaintained:
		p.CleanLowSample = 0
	}
	return observed, false, false
}
