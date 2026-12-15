package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPlainNotificationStripsMarkdownPreservesContent(t *testing.T) {
	input := "# Weekly update\n\n" +
		"**Backup** is _healthy_ and [report](https://example.com/r) is ready.\n\n" +
		"- item one\n* item two\n\n" +
		"> quoted **text**\n\n" +
		"```bash\necho **raw** and _code_\n```\n\n" +
		"Unicode: नमस्ते — 你好 🚀"
	got := plainNotification(input)
	for _, want := range []string{
		"Weekly update",
		"Backup is healthy and report (https://example.com/r) is ready.",
		"- item one\n- item two",
		"quoted text",
		"echo **raw** and _code_",
		"Unicode: नमस्ते — 你好 🚀",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plain notification missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "**Backup**") || strings.Contains(got, "```") || strings.Contains(got, "_healthy_") {
		t.Errorf("markdown presentation remained in notification:\n%s", got)
	}
}

func TestPlainNotificationPreservesInlineCodeAndLinks(t *testing.T) {
	got := plainNotification("Run `speak_config_value` then see [docs](https://example.com/docs).")
	if got != "Run speak_config_value then see docs (https://example.com/docs)." {
		t.Fatalf("unexpected conversion: %q", got)
	}
}

func TestPlainNotificationKeepsShortAcknowledgementsClear(t *testing.T) {
	for _, input := range []string{
		"Assistant finished. Open the chat for details.",
		"Approval needed. Open the Assistant chat to review the request.",
		"Could not verify completion. Check the Assistant chat before repeating this request.",
	} {
		if got := plainNotification(input); got != input {
			t.Errorf("plainNotification(%q) = %q", input, got)
		}
	}
}

func TestPlainNotificationTrimsAfterConversionOnRunes(t *testing.T) {
	input := strings.Repeat("**क** ", 400) + "🚀"
	got := plainNotification(input)
	if !utf8.ValidString(got) {
		t.Fatal("truncated notification is not valid UTF-8")
	}
	if n := len([]rune(got)); n > notificationRuneLimit {
		t.Fatalf("notification has %d runes, limit %d", n, notificationRuneLimit)
	}
	if strings.Contains(got, "**") {
		t.Fatalf("markdown remained after trim: %q", got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("long notification was not trimmed: suffix %q", got[max(0, len(got)-8):])
	}
	if !strings.Contains(got, "क") {
		t.Fatal("Unicode content was lost")
	}
}

func TestVoiceNotificationUsesPlainTextForHomeAssistant(t *testing.T) {
	var received struct {
		Title   string `json:"title"`
		Message string `json:"message"`
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/services/notify/mobile_app_test" || r.Header.Get("Authorization") != "Bearer home-token" {
			t.Errorf("unexpected Home Assistant request %s %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if err := json.Unmarshal(body, &received); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	v := &voiceRelay{
		homeURL: upstream.URL, homeToken: "home-token", phoneService: "mobile_app_test",
		client: upstream.Client(),
	}
	if err := v.notify(t.Context(), "**Done** with [details](https://example.com/detail)."); err != nil {
		t.Fatal(err)
	}
	if received.Title != "Ask Lab" {
		t.Fatalf("title = %q", received.Title)
	}
	if received.Message != "Done with details (https://example.com/detail)." {
		t.Fatalf("message = %q", received.Message)
	}
}
