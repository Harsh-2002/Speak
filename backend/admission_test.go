package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestBrowserAvailabilityMatchesSubmission(t *testing.T) {
	t.Setenv("GLOBAL_REQUESTS_PER_HOUR", "13")
	t.Setenv("BROWSER_REQUESTS_PER_IP_PER_HOUR", "12")
	handler := newServer("", "", "").Handler
	request := func(method, path, ip string, status int, code string) {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr = ip + ":1234"
		req.Header.Set("Content-Type", "multipart/form-data; boundary=test")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s %s = %d, want %d", method, path, response.Code, status)
		}
		if code != "" {
			var body struct {
				Code  string `json:"code"`
				Retry int    `json:"retry_after_seconds"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Code != code ||
				body.Retry < 3500 || body.Retry > 3600 || response.Header().Get("Retry-After") != strconv.Itoa(body.Retry) {
				t.Fatalf("unexpected limit response: %s", response.Body.String())
			}
		}
	}
	const available = "/api/transcribe/availability"
	const submit = "/api/transcribe"
	for range 12 {
		request("GET", available, "192.0.2.1", 204, "")
		request("GET", available, "192.0.2.1", 204, "")
		request("POST", submit, "192.0.2.1", 400, "")
	}
	request("GET", available, "192.0.2.1", 429, "ip_limit")
	request("POST", submit, "192.0.2.1", 429, "ip_limit")
	request("GET", available, "192.0.2.2", 204, "")
	request("POST", submit, "192.0.2.2", 400, "")
	request("GET", available, "192.0.2.3", 429, "global_limit")
	request("POST", submit, "192.0.2.3", 429, "global_limit")
}

func TestBrowserAdmissionBusyThenRecovers(t *testing.T) {
	old := time.Now().Add(-time.Hour)
	a := browserAdmission{
		global: &globalLimiter{limit: 2, hits: []time.Time{old}},
		slots:  make(chan struct{}, 1), ipLimit: 1,
		states: map[string]*ipState{"first": {hits: []time.Time{old}}},
	}
	if block := a.check("first", true); block != nil {
		t.Fatalf("expired limits should allow admission: %+v", block)
	}
	if block := a.check("second", false); block == nil || block.status != http.StatusServiceUnavailable {
		t.Fatalf("expected queue-full preflight, got %+v", block)
	}
	a.release("first")
	if block := a.check("second", true); block != nil {
		t.Fatalf("queue should be available after release: %+v", block)
	}
	a.release("second")
}
