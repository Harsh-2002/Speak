package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os/exec"
	"strings"
	"time"

	gomanize "github.com/budhash/gomanize"
	"github.com/coder/websocket"
)

const livePCMBytesPerSecond = 16000 * 2

func livePreviewModels(tinyAvailable, crispAvailable bool, asrURL, mayaURL string) []string {
	var models []string
	if tinyAvailable {
		models = append(models, "tinyasr")
	}
	if crispAvailable && asrURL != "" && env("SPEAK_LIVE_COHERE", "false") == "true" {
		models = append(models, "cohere")
	}
	if crispAvailable && mayaURL != "" && env("SPEAK_LIVE_MAYA", "false") == "true" {
		models = append(models, "maya")
	}
	return models
}

type liveSource struct {
	command string
	args    []string
	events  func([]byte) (string, bool)
}

func (source liveSource) serve(ctx context.Context, socket *websocket.Conn) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(maxAudioSeconds()+10)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, source.command, source.args...)
	cmd.Env = []string{"LANG=C", "HOME=/tmp"}
	input, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		return
	}
	if err := cmd.Start(); err != nil {
		input.Close()
		output.Close()
		log.Printf("live transcription worker could not start: %T", err)
		return
	}

	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		defer input.Close()
		defer cancel()
		forwardLivePCM(ctx, socket, input)
	}()

	events := bufio.NewScanner(output)
	events.Buffer(make([]byte, 4096), 256<<10)
	for events.Scan() {
		text, changed := source.events(events.Bytes())
		if !changed {
			continue
		}
		message, err := json.Marshal(struct {
			Text string `json:"text"`
		}{text})
		if err != nil {
			break
		}
		writeCtx, done := context.WithTimeout(ctx, 3*time.Second)
		err = socket.Write(writeCtx, websocket.MessageText, message)
		done()
		if err != nil {
			break
		}
	}
	cancel()
	_ = cmd.Wait()
	<-inputDone
}

func forwardLivePCM(ctx context.Context, socket *websocket.Conn, input io.Writer) {
	socket.SetReadLimit(6400)
	started := time.Now()
	bytesReceived := 0
	for {
		readCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		kind, samples, err := socket.Read(readCtx)
		cancel()
		if err != nil {
			return
		}
		if kind == websocket.MessageText && string(samples) == "paused" {
			continue
		}
		if kind != websocket.MessageBinary || len(samples) == 0 || len(samples)%2 != 0 {
			_ = socket.Close(websocket.StatusUnsupportedData, "expected mono PCM16")
			return
		}
		bytesReceived += len(samples)
		if float64(bytesReceived)/livePCMBytesPerSecond > time.Since(started).Seconds()+3 ||
			bytesReceived > maxAudioSeconds()*livePCMBytesPerSecond {
			_ = socket.Close(websocket.StatusPolicyViolation, "audio exceeded the live limit")
			return
		}
		if _, err := input.Write(samples); err != nil {
			return
		}
	}
}

type previewWords struct {
	Text string `json:"text"`
	Join bool   `json:"join"`
}

func appendPreviewWords(text string, words []previewWords) string {
	var output strings.Builder
	output.WriteString(text)
	for _, word := range words {
		if output.Len() != 0 && !word.Join {
			output.WriteByte(' ')
		}
		output.WriteString(word.Text)
	}
	return previewTail(output.String())
}

// Keep only a small preview window. The full recording goes through the
// existing transcription path and is the only version saved to history.
func previewTail(text string) string {
	runes := []rune(text)
	if len(runes) > 500 {
		return string(runes[len(runes)-500:])
	}
	return text
}

func tinyASRLiveEvents() func([]byte) (string, bool) {
	var committed, partial, previous string
	return func(line []byte) (string, bool) {
		var events []struct {
			Type  string         `json:"type"`
			Words []previewWords `json:"words"`
			Open  []previewWords `json:"open"`
			Tail  []previewWords `json:"tail"`
		}
		if json.Unmarshal(line, &events) != nil {
			return "", false
		}
		for _, event := range events {
			switch event.Type {
			case "commit":
				committed = appendPreviewWords(committed, event.Words)
				partial = ""
			case "replace":
				committed = appendPreviewWords("", event.Words)
				partial = ""
			case "partial":
				partial = appendPreviewWords(appendPreviewWords("", event.Open), event.Tail)
			}
		}
		text := previous
		if len(events) != 0 {
			text = previewTail(strings.TrimSpace(committed + " " + partial))
		}
		changed := text != previous
		previous = text
		return text, changed
	}
}

func crispLiveEvents(romanizer *gomanize.Gomanize) func([]byte) (string, bool) {
	var committed, previous string
	return func(line []byte) (string, bool) {
		var event struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(line, &event) != nil || (event.Type != "partial" && event.Type != "final") {
			return "", false
		}
		if romanizer != nil {
			event.Text = romanizeMayaText(event.Text, romanizer)
		}
		text := previewTail(strings.TrimSpace(committed + " " + strings.TrimSpace(event.Text)))
		if event.Type == "final" {
			committed = text
		}
		changed := text != previous
		previous = text
		return text, changed
	}
}

func crispLiveSource(binary, model, language string, romanizer *gomanize.Gomanize) liveSource {
	source := liveSource{
		command: binary,
		args: []string{"-t", "2", "--stream", "--stream-json", "--stream-realtime",
			"--stream-step", "1200", "--stream-partial-decode-ms", "1600", "--stream-partial-tail-sec", "6",
			"--stream-final-mode", "prefix", "--vad", "-vm", "/models/ggml-silero-v6.3.0.bin"},
	}
	if model == "maya" {
		mode := resolveMayaMode(language)
		source.args = append(source.args, "--backend", "qwen3", "-m", "/models/maya-transcribe-q4_k.gguf",
			"-l", mode.Language, "--context", mode.Style)
		source.events = crispLiveEvents(romanizer)
	} else {
		if language == "" {
			language = "auto"
		}
		source.args = append(source.args, "--backend", "cohere_v2", "-m", "/models/nano-q4.gguf", "-l", language)
		source.events = crispLiveEvents(nil)
	}
	return source
}

func liveHandler(choose func(*http.Request) (liveSource, bool)) http.HandlerFunc {
	slot := make(chan struct{}, 1)
	limit := &globalLimiter{limit: globalRequestsPerHour()}
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if r.Header.Get("Origin") == "" || !sameOrigin(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-origin request refused"})
			return
		}
		source, ok := choose(r)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "live transcription is not available for that model and language"})
			return
		}
		select {
		case slot <- struct{}{}:
			defer release(slot)
		default:
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "live transcription is busy"})
			return
		}
		if allowed, _ := limit.admit(time.Now()); !allowed {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "live transcription limit reached"})
			return
		}
		// sameOrigin above checks scheme and the forwarded public host/port.
		socket, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer socket.CloseNow()
		source.serve(r.Context(), socket)
	}
}
