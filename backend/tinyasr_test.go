package main

import (
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTinyASRSelectorRequiresRuntimeAndModels(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "transcribe")
	t.Setenv("SPEAK_TINYASR_BINARY", binary)
	t.Setenv("SPEAK_TINYASR_MODELS", dir)
	page := func() string {
		t.Helper()
		response := httptest.NewRecorder()
		newServer("", "", "").Handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
		if response.Code != http.StatusOK {
			t.Fatalf("page status = %d", response.Code)
		}
		return response.Body.String()
	}
	if !strings.Contains(page(), `data-speech="{}"`) {
		t.Fatal("TinyASR is visible without its runtime")
	}
	for _, name := range []string{"transcribe", "silero_vad.onnx", "en-es-it-pt.tzf", "hi-mr-ur.tzf"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(html.UnescapeString(page()), `"tinyASRLanguages"`) {
		t.Fatal("TinyASR is hidden despite having its runtime and models")
	}
	if err := os.Remove(filepath.Join(dir, "hi-mr-ur.tzf")); err != nil {
		t.Fatal(err)
	}
	engine := loadTinyASR(binary, dir)
	if strings.Join(engine.codes, ",") != "en,es,it,pt" {
		t.Fatalf("missing pack changed unrelated languages: %v", engine.codes)
	}
}

func TestReadTinyASRJoinsPunctuationAcrossChunks(t *testing.T) {
	input := `[{"text":"Hello"}]` + "\n" + `[{"text":",","join":true},{"text":"world"},{"text":"!","join":true}]`
	got, err := readTinyASR(strings.NewReader(input))
	if err != nil || got != "Hello, world!" {
		t.Fatalf("transcript = %q, error = %v", got, err)
	}
	if _, err := readTinyASR(strings.NewReader(`[{"text":"unfinished"`)); err == nil {
		t.Fatal("truncated output was accepted")
	}
}
