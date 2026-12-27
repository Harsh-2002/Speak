package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLiveEventsReplacePartialsAndKeepCommits(t *testing.T) {
	tiny := tinyASRLiveEvents()
	crisp := crispLiveEvents(nil)
	tests := []struct {
		next func([]byte) (string, bool)
		json string
		want string
	}{
		{tiny, `[{"type":"partial","open":[{"text":"The"}],"tail":[{"text":"cat"}]}]`, "The cat"},
		{tiny, `[{"type":"partial","open":[{"text":"The"}],"tail":[{"text":"dog"}]}]`, "The dog"},
		{tiny, `[{"type":"commit","words":[{"text":"The dog."}]}]`, "The dog."},
		{tiny, `[{"type":"partial","tail":[{"text":"Hello"}]}]`, "The dog. Hello"},
		{crisp, `{"type":"partial","text":"The cat"}`, "The cat"},
		{crisp, `{"type":"final","text":"The dog."}`, "The dog."},
		{crisp, `{"type":"partial","text":"Hello"}`, "The dog. Hello"},
	}
	for _, test := range tests {
		got, changed := test.next([]byte(test.json))
		if got != test.want || !changed {
			t.Fatalf("%s produced (%q, %t), want %q", test.json, got, changed, test.want)
		}
	}
}

func TestLiveRejectsCrossOriginBeforeStartingAnEngine(t *testing.T) {
	handler := liveHandler(func(*http.Request) (liveSource, bool) {
		t.Fatal("cross-origin request reached model selection")
		return liveSource{}, false
	})
	request := httptest.NewRequest(http.MethodGet, "https://speak.example/api/live", nil)
	request.Header.Set("Origin", "https://somewhere.example")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.Code)
	}
}
