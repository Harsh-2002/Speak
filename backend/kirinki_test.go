package main

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

type capturedUpstream struct {
	mu       sync.Mutex
	calls    int
	path     string
	auth     string
	filename string
	fileBody string
	fields   url.Values
	text     string
}

func (c *capturedUpstream) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/audio/transcriptions", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			http.Error(w, "missing file", http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(file)
		_ = file.Close()
		c.mu.Lock()
		c.calls++
		c.path = r.URL.Path
		c.auth = r.Header.Get("Authorization")
		c.filename = header.Filename
		c.fileBody = string(body)
		c.fields = r.MultipartForm.Value
		format := strings.ToLower(r.FormValue("response_format"))
		text := c.text
		c.mu.Unlock()
		if format == "text" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, text)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"`+text+`"}`)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func (c *capturedUpstream) snapshot() (int, url.Values, string, string, string, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fields := url.Values{}
	for k, v := range c.fields {
		fields[k] = append([]string(nil), v...)
	}
	return c.calls, fields, c.path, c.auth, c.filename, c.fileBody
}

func kirinkiMultipartRequest(t *testing.T, fields map[string]string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for k, v := range fields {
		if err := writer.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	part, err := writer.CreateFormFile("file", "note.webm")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("synthetic-audio")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/transcribe", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer caller-key")
	return req
}

func TestValidKirinkiLanguage(t *testing.T) {
	for _, language := range []string{"", "auto", "en"} {
		if !validKirinkiLanguage(language) {
			t.Errorf("validKirinkiLanguage(%q) = false, want true", language)
		}
	}
	for _, language := range []string{"hi", "hinglish", "fr", "ko"} {
		if validKirinkiLanguage(language) {
			t.Errorf("validKirinkiLanguage(%q) = true, want false", language)
		}
	}
}

func TestKeyedKirinkiRouting(t *testing.T) {
	cohere := &capturedUpstream{text: "cohere text"}
	maya := &capturedUpstream{text: "maya text"}
	kirinki := &capturedUpstream{text: "kirinki text"}
	cohereSrv := cohere.server(t)
	mayaSrv := maya.server(t)
	kirinkiSrv := kirinki.server(t)
	handler := keyedTranscriptionHandler(cohereSrv.URL, mayaSrv.URL, kirinkiSrv.URL, http.DefaultClient, nil)

	// Existing default must remain Cohere.
	rec := httptest.NewRecorder()
	handler(rec, kirinkiMultipartRequest(t, map[string]string{"language": "en"}))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "cohere text") {
		t.Fatalf("default route = %d %q", rec.Code, rec.Body.String())
	}
	if calls, _, _, auth, _, body := cohere.snapshot(); calls != 1 || auth != "Bearer caller-key" || body != "synthetic-audio" {
		t.Fatalf("unexpected Cohere upstream call: calls=%d auth=%q body=%q", calls, auth, body)
	}

	// Kirinki: JSON, English normalization, no model/language leak.
	rec = httptest.NewRecorder()
	handler(rec, kirinkiMultipartRequest(t, map[string]string{
		"model":           "kirinki",
		"language":        "auto",
		"response_format": "json",
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("kirinki json status = %d body=%q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Fatalf("kirinki json content-type = %q", got)
	}
	calls, fields, path, auth, filename, body := kirinki.snapshot()
	if calls != 1 || path != "/v1/audio/transcriptions" || auth != "Bearer caller-key" ||
		filename != "note.webm" || body != "synthetic-audio" {
		t.Fatalf("unexpected Kirinki upstream request: calls=%d path=%q auth=%q filename=%q body=%q",
			calls, path, auth, filename, body)
	}
	if got := fields.Get("language"); got != "en" {
		t.Fatalf("Kirinki forwarded language = %q, want en", got)
	}
	if _, present := fields["model"]; present {
		t.Fatalf("model field leaked to engine: %v", fields)
	}
	if calls, _, _, _, _, _ := cohere.snapshot(); calls != 1 {
		t.Fatalf("Cohere unexpectedly called %d times", calls)
	}

	// Kirinki plain text pass-through.
	rec = httptest.NewRecorder()
	handler(rec, kirinkiMultipartRequest(t, map[string]string{
		"model":           "kirinki",
		"language":        "en",
		"response_format": "text",
	}))
	if rec.Code != http.StatusOK || rec.Body.String() != "kirinki text" {
		t.Fatalf("kirinki text = %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
		t.Fatalf("kirinki text content-type = %q", got)
	}
}

func TestKeyedKirinkiValidation(t *testing.T) {
	kirinki := &capturedUpstream{text: "should not run"}
	srv := kirinki.server(t)
	handler := keyedTranscriptionHandler("http://127.0.0.1:1", "", srv.URL, http.DefaultClient, nil)
	tests := []struct {
		name   string
		fields map[string]string
		status int
	}{
		{"reject_hindi", map[string]string{"model": "kirinki", "language": "hi"}, http.StatusBadRequest},
		{"reject_hinglish", map[string]string{"model": "kirinki", "language": "hinglish"}, http.StatusBadRequest},
		{"reject_format", map[string]string{"model": "kirinki", "language": "en", "response_format": "srt"}, http.StatusBadRequest},
		{"unknown_model", map[string]string{"model": "other", "language": "en"}, http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler(rec, kirinkiMultipartRequest(t, tc.fields))
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d, body=%q", rec.Code, tc.status, rec.Body.String())
			}
		})
	}
	if calls, _, _, _, _, _ := kirinki.snapshot(); calls != 0 {
		t.Fatalf("invalid requests reached Kirinki %d times", calls)
	}

	missing := keyedTranscriptionHandler("http://127.0.0.1:1", "", "", http.DefaultClient, nil)
	rec := httptest.NewRecorder()
	missing(rec, kirinkiMultipartRequest(t, map[string]string{"model": "kirinki", "language": "en"}))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing Kirinki URL status = %d, want 503", rec.Code)
	}
}
