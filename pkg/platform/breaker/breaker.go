package breaker

import (
	"sync"
	"time"
)

type State string

const (
	StateClosed   State = "CLOSED"
	StateOpen     State = "OPEN"
	StateHalfOpen State = "HALF_OPEN"
)

type Snapshot struct {
	Key                 string    `json:"key"`
	State               State     `json:"state"`
	ConsecutiveFailures int       `json:"consecutive_failures"`
	MaxFailures         int       `json:"max_failures"`
	OpenUntil           time.Time `json:"open_until,omitempty"`
}

type entry struct {
	state               State
	consecutiveFailures int
	maxFailures         int
	openDuration        time.Duration
	openUntil           time.Time
	halfOpenInFlight    bool
}

// Registry manages per-router three-state circuit breakers (Closed -> Open -> Half-Open, LiveOps 03.1).
type Registry struct {
	mu      sync.Mutex
	entries map[string]*entry
}

func NewRegistry() *Registry {
	return &Registry{
		entries: make(map[string]*entry),
	}
}

func (r *Registry) getOrCreateLocked(key string, maxFailures int, openDur time.Duration) *entry {
	if maxFailures <= 0 {
		maxFailures = 5
	}
	if openDur <= 0 {
		openDur = 30 * time.Second
	}
	e, ok := r.entries[key]
	if !ok {
		e = &entry{
			state:        StateClosed,
			maxFailures:  maxFailures,
			openDuration: openDur,
		}
		r.entries[key] = e
		return e
	}
	e.maxFailures = maxFailures
	e.openDuration = openDur
	return e
}

// Allow checks whether a request to key is allowed under the circuit breaker policy.
func (r *Registry) Allow(key string, maxFailures int, openDur time.Duration, now time.Time) (bool, State) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.getOrCreateLocked(key, maxFailures, openDur)
	switch e.state {
	case StateClosed:
		return true, StateClosed
	case StateOpen:
		if !now.Before(e.openUntil) {
			e.state = StateHalfOpen
			e.halfOpenInFlight = true
			return true, StateHalfOpen
		}
		return false, StateOpen
	case StateHalfOpen:
		if e.halfOpenInFlight {
			return false, StateHalfOpen
		}
		e.halfOpenInFlight = true
		return true, StateHalfOpen
	default:
		return true, StateClosed
	}
}

// Record records the upstream outcome for key and transitions the state machine deterministically.
func (r *Registry) Record(key string, maxFailures int, openDur time.Duration, succeeded bool, now time.Time) State {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.getOrCreateLocked(key, maxFailures, openDur)
	if succeeded {
		e.state = StateClosed
		e.consecutiveFailures = 0
		e.openUntil = time.Time{}
		e.halfOpenInFlight = false
		return e.state
	}
	e.consecutiveFailures++
	e.halfOpenInFlight = false
	if e.state == StateHalfOpen || e.consecutiveFailures >= e.maxFailures {
		e.state = StateOpen
		e.openUntil = now.Add(e.openDuration)
	}
	return e.state
}

// StateOf returns the current snapshot of a breaker key.
func (r *Registry) StateOf(key string, now time.Time) Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[key]
	if !ok {
		return Snapshot{Key: key, State: StateClosed, MaxFailures: 5}
	}
	st := e.state
	if st == StateOpen && !now.Before(e.openUntil) {
		st = StateHalfOpen
	}
	return Snapshot{
		Key:                 key,
		State:               st,
		ConsecutiveFailures: e.consecutiveFailures,
		MaxFailures:         e.maxFailures,
		OpenUntil:           e.openUntil,
	}
}

// ListSnapshots returns all active breaker snapshots for gateway telemetry views.
func (r *Registry) ListSnapshots(now time.Time) []Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Snapshot, 0, len(r.entries))
	for k, e := range r.entries {
		st := e.state
		if st == StateOpen && !now.Before(e.openUntil) {
			st = StateHalfOpen
		}
		out = append(out, Snapshot{
			Key:                 k,
			State:               st,
			ConsecutiveFailures: e.consecutiveFailures,
			MaxFailures:         e.maxFailures,
			OpenUntil:           e.openUntil,
		})
	}
	return out
}
