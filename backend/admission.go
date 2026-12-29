package main

import (
	"net/http"
	"strconv"
	"sync"
	"time"
)

type ipState struct {
	active bool
	hits   []time.Time
}

type admissionBlock struct {
	status int
	code   string
	detail string
	retry  int
}

func (b admissionBlock) respond(w http.ResponseWriter) {
	w.Header().Set("Retry-After", strconv.Itoa(b.retry))
	writeJSON(w, b.status, map[string]any{"code": b.code, "error": b.detail, "retry_after_seconds": b.retry})
}

func retryInSeconds(until, now time.Time) int {
	return max(1, int((until.Sub(now)+time.Second-1)/time.Second))
}

type browserAdmission struct {
	mu        sync.Mutex
	states    map[string]*ipState
	global    *globalLimiter
	slots     chan struct{}
	ipLimit   int
	nextSweep time.Time
}

// A preflight sees the same limits as a submission without taking a slot or spending quota.
func (a *browserAdmission) check(ip string, consume bool) *admissionBlock {
	a.mu.Lock()
	defer a.mu.Unlock()

	now := time.Now()
	state := a.states[ip]
	if state != nil {
		cutoff := now.Add(-time.Hour)
		first := 0
		for first < len(state.hits) && !state.hits[first].After(cutoff) {
			first++
		}
		state.hits = state.hits[first:]
		if len(state.hits) >= a.ipLimit {
			return &admissionBlock{429, "ip_limit", "This connection has reached its hourly transcription limit.", retryInSeconds(state.hits[0].Add(time.Hour), now)}
		}
		if state.active {
			return &admissionBlock{429, "ip_busy", "A transcription from this connection is already in progress.", 5}
		}
	}
	if len(a.slots) == cap(a.slots) {
		return &admissionBlock{503, "queue_full", "The transcription queue is full.", 30}
	}
	if ok, retry := a.global.check(now, consume); !ok {
		return &admissionBlock{429, "global_limit", "Speak has reached its hourly transcription limit.", retry}
	}
	if consume {
		if !now.Before(a.nextSweep) {
			cutoff := now.Add(-time.Hour)
			for addr, prior := range a.states {
				if addr != ip && !prior.active && (len(prior.hits) == 0 || !prior.hits[len(prior.hits)-1].After(cutoff)) {
					delete(a.states, addr)
				}
			}
			a.nextSweep = now.Add(time.Hour)
		}
		a.slots <- struct{}{}
		if state == nil {
			state = &ipState{}
			a.states[ip] = state
		}
		state.hits = append(state.hits, now)
		state.active = true
	}
	return nil
}

func (a *browserAdmission) release(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	<-a.slots
	a.states[ip].active = false
}
