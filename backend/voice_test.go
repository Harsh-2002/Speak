package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestVoiceRequestSurvivesRestartAndNotifiesMatchingResult(t *testing.T) {
	const id = "01234567-abcd-ef01-2345-6789abcdef01"
	started, release, notified := make(chan struct{}), make(chan struct{}), make(chan string, 1)
	var attempts atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/session/ses_test":
			if r.Method != http.MethodGet {
				t.Error("incorrect session lookup method")
			}
			w.Write([]byte(`{"data":{"id":"ses_test","title":"Assistant","agent":"build","model":{"id":"gpt-6.2-sol","providerID":"openai","variant":"medium"},"location":{"directory":"/workspace/lab"}}}`))
		case "/api/session/ses_test/prompt":
			attempts.Add(1)
			var input map[string]string
			if json.NewDecoder(r.Body).Decode(&input) != nil || input["id"] != "msg_voice_"+id ||
				input["delivery"] != "queue" || input["text"] != "How full is the backup disk?" {
				t.Error("incorrect OpenCode prompt")
			}
		case "/api/experimental/session/ses_test/wait":
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
			}
			w.WriteHeader(http.StatusNoContent)
		case "/api/session/ses_test/message":
			w.Write([]byte(`{"data":[
				{"type":"idle","outcome":"succeeded"},
				{"type":"assistant","content":[{"type":"text","text":"Unrelated answer"}]},
				{"type":"user","id":"msg_other"},
				{"type":"idle","outcome":"succeeded"},
				{"type":"assistant","content":[{"type":"reasoning","text":"private"},{"type":"text","text":"Backup disk has 312 GB free."}]},
				{"type":"user","id":"msg_voice_` + id + `"}],"cursor":{}}`))
		case "/private-topic":
			if r.Header.Get("Authorization") != "Bearer test-publisher" || r.Header.Get("Title") != "Ask Lab" {
				t.Error("incorrect push headers")
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error("could not read push body")
			}
			notified <- string(body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	dir := t.TempDir()
	newRelay := func() *voiceRelay {
		return &voiceRelay{
			dir: dir, key: "test-key", server: upstream.URL, session: "ses_test",
			pushURL: upstream.URL + "/private-topic", pushToken: "test-publisher",
			client: upstream.Client(), wake: make(chan struct{}, 1),
		}
	}
	first := newRelay()
	post := func(v *voiceRelay, key, text string) int {
		body, _ := json.Marshal(map[string]string{"id": id, "text": text})
		r := httptest.NewRequest(http.MethodPost, "/v1/voice/requests", strings.NewReader(string(body)))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		v.submit(w, r)
		return w.Code
	}
	const text = "How full is the backup disk?"
	if code := post(first, "wrong", text); code != http.StatusUnauthorized {
		t.Fatalf("wrong key status = %d", code)
	}
	if code := post(first, "test-key", text); code != http.StatusAccepted {
		t.Fatalf("status = %d", code)
	}
	if attempts.Load() != 0 {
		t.Fatal("HTTP acknowledgement depended on OpenCode")
	}

	second := newRelay()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopped := make(chan struct{})
	go func() {
		second.run(ctx)
		close(stopped)
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("restarted worker did not resume request")
	}
	if post(second, "test-key", text) != http.StatusAccepted ||
		post(second, "test-key", "a different request") != http.StatusConflict {
		t.Fatal("request id was not reserved for the original transcript")
	}
	close(release)
	select {
	case body := <-notified:
		if body != "Backup disk has 312 GB free." {
			t.Fatalf("notification used wrong content: %q", body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no push after completion")
	}
	cancel()
	<-stopped
	if attempts.Load() != 1 {
		t.Fatal("original prompt ran more than once")
	}
}
