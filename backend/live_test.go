package main

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestLivePreviewModelOptIn(t *testing.T) {
	const cohere = "http://cohere"
	const maya = "http://maya"
	for _, tt := range []struct {
		name                        string
		cohereFlag, mayaFlag        string
		tinyAvailable, crispPresent bool
		asrURL, mayaURL             string
		want                        []string
	}{
		{"default with all engines", "", "", true, true, cohere, maya, []string{"tinyasr"}},
		{"without TinyASR", "", "", false, true, cohere, maya, nil},
		{"Cohere opt-in", "true", "false", true, true, cohere, maya, []string{"tinyasr", "cohere"}},
		{"Maya opt-in", "false", "true", true, true, cohere, maya, []string{"tinyasr", "maya"}},
		{"no Maya endpoint", "true", "true", false, true, cohere, "", []string{"cohere"}},
		{"no rolling decoder", "true", "true", true, false, cohere, maya, []string{"tinyasr"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("SPEAK_LIVE_COHERE", tt.cohereFlag)
			t.Setenv("SPEAK_LIVE_MAYA", tt.mayaFlag)
			got := livePreviewModels(tt.tinyAvailable, tt.crispPresent, tt.asrURL, tt.mayaURL)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("live models = %v, want %v", got, tt.want)
			}
		})
	}
}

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
