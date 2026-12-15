package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeOpenCodeSession struct {
	Template voiceSessionTemplate
}

type fakeOpenCode struct {
	mu            sync.Mutex
	sessions      map[string]fakeOpenCodeSession
	prompts       map[string][]string
	createIDs     []string
	notifications []string
	failCreate    bool
	reply         string
	removed       map[string]bool
}

func newFakeOpenCode(t *testing.T) (*fakeOpenCode, *httptest.Server) {
	t.Helper()
	f := &fakeOpenCode{
		sessions: make(map[string]fakeOpenCodeSession),
		prompts:  make(map[string][]string),
		removed:  make(map[string]bool),
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.URL.Path == "/notify":
			body, _ := io.ReadAll(r.Body)
			f.notifications = append(f.notifications, string(body))
			w.WriteHeader(http.StatusOK)
		case strings.HasPrefix(r.URL.Path, "/api/experimental/session/") && strings.HasSuffix(r.URL.Path, "/wait"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/experimental/session/"), "/wait")
			if _, ok := f.sessions[id]; !ok || f.removed[id] {
				writeFakeError(w, http.StatusNotFound, "SessionNotFoundError")
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/api/session" && r.Method == http.MethodPost:
			var req voiceSessionCreateRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			f.createIDs = append(f.createIDs, req.ID)
			if f.failCreate {
				f.failCreate = false
				// Simulate the server creating the session but the response being lost.
				if _, ok := f.sessions[req.ID]; !ok {
					f.sessions[req.ID] = fakeOpenCodeSession{Template: voiceSessionTemplate{
						Title: req.Title, Agent: req.Agent, Model: req.Model, Location: req.Location,
					}}
				}
				http.Error(w, "temporary upstream failure", http.StatusInternalServerError)
				return
			}
			s, ok := f.sessions[req.ID]
			if !ok {
				if req.Location == nil || req.Location.Directory == "" {
					writeFakeError(w, http.StatusBadRequest, "InvalidRequestError")
					return
				}
				s = fakeOpenCodeSession{Template: voiceSessionTemplate{
					Title: req.Title, Agent: req.Agent, Model: req.Model, Location: req.Location,
				}}
				f.sessions[req.ID] = s
			}
			writeFakeSession(w, req.ID, s.Template)
		case strings.HasPrefix(r.URL.Path, "/api/session/"):
			rest := strings.TrimPrefix(r.URL.Path, "/api/session/")
			parts := strings.Split(rest, "/")
			id := parts[0]
			s, ok := f.sessions[id]
			if !ok || f.removed[id] {
				writeFakeError(w, http.StatusNotFound, "SessionNotFoundError")
				return
			}
			switch {
			case len(parts) == 1 && r.Method == http.MethodGet:
				writeFakeSession(w, id, s.Template)
			case len(parts) == 2 && parts[1] == "prompt" && r.Method == http.MethodPost:
				var input map[string]string
				_ = json.NewDecoder(r.Body).Decode(&input)
				f.prompts[id] = append(f.prompts[id], input["id"])
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"data":{"id":"` + input["id"] + `"}}`))
			case len(parts) == 2 && parts[1] == "wait" && r.Method == http.MethodPost:
				w.WriteHeader(http.StatusNoContent)
			case len(parts) == 2 && parts[1] == "message" && r.Method == http.MethodGet:
				ids := f.prompts[id]
				if len(ids) == 0 {
					writeFakeError(w, http.StatusNotFound, "SessionNotFoundError")
					return
				}
				reply := f.reply
				if reply == "" {
					reply = "**Done** with [details](https://example.com/detail)."
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"data":[{"type":"idle","outcome":"succeeded"},{"type":"assistant","content":[{"type":"text","text":%q}]},{"type":"user","id":%q}],"cursor":{}}`, reply, ids[len(ids)-1])
			case len(parts) == 2 && parts[1] == "permission" && r.Method == http.MethodGet:
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[]}`))
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	return f, server
}

func writeFakeError(w http.ResponseWriter, status int, tag string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"_tag":%q,"message":%q}`, tag, tag)
}

func writeFakeSession(w http.ResponseWriter, id string, tmpl voiceSessionTemplate) {
	w.Header().Set("Content-Type", "application/json")
	data := map[string]any{"id": id, "title": tmpl.Title}
	if tmpl.Agent != "" {
		data["agent"] = tmpl.Agent
	}
	if tmpl.Model != nil {
		data["model"] = tmpl.Model
	}
	if tmpl.Location != nil {
		data["location"] = tmpl.Location
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

func testAssistantTemplate() *voiceSessionTemplate {
	return &voiceSessionTemplate{
		Title:    "Assistant",
		Agent:    "build",
		Model:    &voiceModelRef{ID: "gpt-6.2-sol", ProviderID: "openai", Variant: "medium"},
		Location: &voiceLocation{Directory: "/workspace/lab"},
	}
}

func newTestRelay(t *testing.T, dir, session, serverURL string) *voiceRelay {
	t.Helper()
	v := &voiceRelay{
		dir: dir, key: "test-key", server: serverURL, session: session,
		operatorSession: session, envTemplate: testAssistantTemplate(),
		pushURL: serverURL + "/notify", pushToken: "test-publisher",
		client: http.DefaultClient, wake: make(chan struct{}, 1),
	}
	if err := v.initSessionState(); err != nil {
		t.Fatal(err)
	}
	return v
}

func queuedJob(t *testing.T, v *voiceRelay, id, text string) voiceJob {
	t.Helper()
	job := voiceJob{ID: id, Text: text, Digest: "digest-" + id, Accepted: time.Now()}
	v.mu.Lock()
	if err := v.save(job); err != nil {
		v.mu.Unlock()
		t.Fatal(err)
	}
	v.mu.Unlock()
	return job
}

func TestVoiceStartupRecreatesMissingSession(t *testing.T) {
	f, upstream := newFakeOpenCode(t)
	defer upstream.Close()
	dir := t.TempDir()
	v := newTestRelay(t, dir, "ses_gone", upstream.URL)
	ctx := context.Background()
	if err := v.initializeSession(ctx); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	if len(f.createIDs) != 1 {
		f.mu.Unlock()
		t.Fatalf("expected one startup replacement, got %v", f.createIDs)
	}
	newID := f.createIDs[0]
	f.mu.Unlock()
	if v.activeSession() != newID {
		t.Fatalf("active session = %q, want %q", v.activeSession(), newID)
	}
	if err := v.initializeSession(ctx); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.createIDs) != 1 {
		t.Fatalf("second initialize created another session: %v", f.createIDs)
	}
}

func TestVoiceRecreatesDeletedSessionForFreshRequestAndPersistsReplacement(t *testing.T) {
	const id = "11111111-1111-1111-1111-111111111111"
	f, upstream := newFakeOpenCode(t)
	defer upstream.Close()
	f.sessions["ses_old"] = fakeOpenCodeSession{Template: *testAssistantTemplate()}
	dir := t.TempDir()
	v := newTestRelay(t, dir, "ses_old", upstream.URL)
	ctx := context.Background()
	if err := v.initializeSession(ctx); err != nil {
		t.Fatal(err)
	}
	// Delete the chat before the fresh prompt. A 404 on prompt must recreate and
	// submit the never-attempted request to the replacement.
	delete(f.sessions, "ses_old")
	job := queuedJob(t, v, id, "What is the status?")
	if err := v.process(ctx, job); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	if len(f.createIDs) != 1 || !strings.HasPrefix(f.createIDs[0], "ses_") {
		f.mu.Unlock()
		t.Fatalf("expected one replacement create, got %v", f.createIDs)
	}
	newID := f.createIDs[0]
	if newID == "ses_old" {
		f.mu.Unlock()
		t.Fatal("replacement reused deleted session ID")
	}
	if got := f.sessions[newID].Template; got.Title != "Assistant" || got.Agent != "build" ||
		got.Model == nil || got.Model.ID != "gpt-6.2-sol" || got.Location == nil || got.Location.Directory != "/workspace/lab" {
		f.mu.Unlock()
		t.Fatalf("replacement template = %+v", got)
	}
	if len(f.prompts[newID]) != 1 || len(f.prompts["ses_old"]) != 0 {
		f.mu.Unlock()
		t.Fatalf("prompt routed to wrong sessions: old=%v new=%v", f.prompts["ses_old"], f.prompts[newID])
	}
	if len(f.notifications) != 1 || !strings.Contains(f.notifications[0], "Done with details (https://example.com/detail).") {
		f.mu.Unlock()
		t.Fatalf("notifications = %v", f.notifications)
	}
	stateData, err := readJSONFile(v.sessionStatePath())
	f.mu.Unlock()
	if err != nil || stateData["active_session"] != newID || stateData["operator_session"] != "ses_old" || stateData["pending_session"] != nil {
		t.Fatalf("session state = %v err=%v", stateData, err)
	}

	// A restart with the same operator session uses the replacement and does not
	// create a second chat.
	v2 := newTestRelay(t, dir, "ses_old", upstream.URL)
	if got := v2.activeSession(); got != newID {
		t.Fatalf("restart active session = %q, want %q", got, newID)
	}
	if err := v2.initializeSession(ctx); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.createIDs) != 1 {
		t.Fatalf("restart created another replacement: %v", f.createIDs)
	}
}

func TestVoiceDoesNotReplaySubmittedRequestAfterSessionDeleted(t *testing.T) {
	const id = "22222222-2222-2222-2222-222222222222"
	f, upstream := newFakeOpenCode(t)
	defer upstream.Close()
	f.sessions["ses_old"] = fakeOpenCodeSession{Template: *testAssistantTemplate()}
	dir := t.TempDir()
	v := newTestRelay(t, dir, "ses_old", upstream.URL)
	ctx := context.Background()
	if err := v.initializeSession(ctx); err != nil {
		t.Fatal(err)
	}
	job := queuedJob(t, v, id, "Already running request")
	job.Session = "ses_old"
	job.Attempted = true
	job.Submitted = true
	v.mu.Lock()
	if err := v.save(job); err != nil {
		v.mu.Unlock()
		t.Fatal(err)
	}
	v.mu.Unlock()
	delete(f.sessions, "ses_old")
	if err := v.process(ctx, job); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	if len(f.createIDs) != 1 {
		t.Fatalf("expected one replacement, got %v", f.createIDs)
	}
	newID := f.createIDs[0]
	if len(f.prompts["ses_old"]) != 0 || len(f.prompts[newID]) != 0 {
		t.Fatalf("submitted request was replayed: old=%v new=%v", f.prompts["ses_old"], f.prompts[newID])
	}
	var notification string
	if len(f.notifications) == 1 {
		notification = f.notifications[0]
	}
	f.mu.Unlock()
	if notification != voiceDeletedResult {
		t.Fatalf("notification = %q, want %q", notification, voiceDeletedResult)
	}
	// A fresh request uses the replacement.
	fresh := queuedJob(t, v, "33333333-3333-3333-3333-333333333333", "Fresh request")
	if err := v.process(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.prompts[newID]) != 1 {
		t.Fatalf("fresh request did not use replacement: %v", f.prompts[newID])
	}
}

func TestVoiceExplicitOperatorSessionBeatsStalePersistedState(t *testing.T) {
	dir := t.TempDir()
	state := voiceSessionState{
		OperatorSession: "ses_old_operator",
		ActiveSession:   "ses_replacement",
		PendingSession:  "ses_pending",
		Template:        testAssistantTemplate(),
	}
	data, _ := json.Marshal(state)
	if err := writeFileForTest(dir+"/session.json", data); err != nil {
		t.Fatal(err)
	}
	v := &voiceRelay{
		dir: dir, session: "ses_new_operator", operatorSession: "ses_new_operator",
		envTemplate: testAssistantTemplate(),
	}
	if err := v.initSessionState(); err != nil {
		t.Fatal(err)
	}
	if v.activeSession() != "ses_new_operator" {
		t.Fatalf("active session = %q, want explicit operator session", v.activeSession())
	}
	got, err := readJSONFile(v.sessionStatePath())
	if err != nil || got["operator_session"] != "ses_new_operator" || got["active_session"] != "ses_new_operator" || got["pending_session"] != nil {
		t.Fatalf("persisted state = %v err=%v", got, err)
	}
}

func TestVoiceReplacementCreateIsIdempotentAcrossRetry(t *testing.T) {
	f, upstream := newFakeOpenCode(t)
	defer upstream.Close()
	dir := t.TempDir()
	v := newTestRelay(t, dir, "ses_deleted", upstream.URL)
	ctx := context.Background()
	f.failCreate = true
	if _, err := v.replaceSession(ctx, "ses_deleted"); err == nil {
		t.Fatal("first create should fail")
	}
	if _, err := v.replaceSession(ctx, "ses_deleted"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.createIDs) != 2 || f.createIDs[0] != f.createIDs[1] {
		t.Fatalf("retry used different create IDs: %v", f.createIDs)
	}
	if len(f.sessions) != 1 {
		t.Fatalf("duplicate replacement chats created: %d", len(f.sessions))
	}
	if got := v.activeSession(); got != f.createIDs[0] {
		t.Fatalf("active session = %q, want %q", got, f.createIDs[0])
	}
}

func TestVoiceSessionNotFoundRequiresAuthoritative404(t *testing.T) {
	if !isSessionNotFound(&voiceHTTPError{StatusCode: http.StatusNotFound, Tag: "SessionNotFoundError"}) {
		t.Fatal("authoritative 404 not recognized")
	}
	for _, err := range []error{
		&voiceHTTPError{StatusCode: http.StatusNotFound, Tag: "LocationNotFoundError"},
		&voiceHTTPError{StatusCode: http.StatusInternalServerError, Tag: "SessionNotFoundError"},
		&voiceHTTPError{StatusCode: http.StatusUnauthorized, Tag: "UnauthorizedError"},
		context.DeadlineExceeded,
	} {
		if isSessionNotFound(err) {
			t.Errorf("non-authoritative error treated as deleted session: %v", err)
		}
	}
}

func readJSONFile(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func writeFileForTest(path string, data []byte) error {
	return os.WriteFile(path, data, 0600)
}

func TestVoiceCompleteReturnsFullOriginalReply(t *testing.T) {
	const id = "44444444-4444-4444-4444-444444444444"
	f, upstream := newFakeOpenCode(t)
	defer upstream.Close()
	long := strings.Repeat("**महत्वपूर्ण** ", 80) + "🚀"
	f.reply = long
	f.sessions["ses_old"] = fakeOpenCodeSession{Template: *testAssistantTemplate()}
	dir := t.TempDir()
	v := newTestRelay(t, dir, "ses_old", upstream.URL)
	ctx := context.Background()
	if err := v.initializeSession(ctx); err != nil {
		t.Fatal(err)
	}
	f.prompts["ses_old"] = []string{"msg_voice_" + id}
	job := queuedJob(t, v, id, "Long reply")
	job.Session = "ses_old"
	job.Attempted = true
	job.Submitted = true
	reply, err := v.complete(ctx, &job)
	if err != nil {
		t.Fatal(err)
	}
	if reply != long {
		t.Fatalf("complete altered the original reply: got %d runes, want %d", len([]rune(reply)), len([]rune(long)))
	}
	if got := plainNotification(reply); len([]rune(got)) > notificationRuneLimit || strings.Contains(got, "**") {
		t.Fatalf("notification was not converted/trimmed: %q", got)
	}
}
