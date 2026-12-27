package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

//go:embed tinyasr-packs.json
var tinyASRPacks []byte

type tinyASR struct {
	binary string
	vad    string
	models map[string]string
	codes  []string
}

func loadTinyASR(binary, dir string) *tinyASR {
	engine := &tinyASR{
		binary: binary,
		vad:    filepath.Join(dir, "silero_vad.onnx"),
		models: make(map[string]string),
	}
	info, err := os.Stat(engine.binary)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return nil
	}
	if !tinyASRFilePresent(engine.vad) {
		return nil
	}
	var packs map[string][]string
	if err := json.Unmarshal(tinyASRPacks, &packs); err != nil {
		panic("invalid embedded TinyASR language catalog: " + err.Error())
	}
	for name, codes := range packs {
		file := filepath.Join(dir, name)
		if !tinyASRFilePresent(file) {
			continue
		}
		for _, code := range codes {
			engine.models[strings.ToLower(code)] = file
			engine.codes = append(engine.codes, code)
		}
	}
	if len(engine.codes) == 0 {
		return nil
	}
	sort.Strings(engine.codes)
	return engine
}

func tinyASRFilePresent(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() != 0
}

func (t *tinyASR) defaultLanguage() string {
	if t.models["en"] != "" {
		return "en"
	}
	return strings.ToLower(t.codes[0])
}

// The existing browser worker slot bounds concurrency. Bound PCM output
// independently of the separate upload-duration check.
func (t *tinyASR) transcribe(ctx context.Context, language, input string, seconds int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	raw, err := os.CreateTemp("", "speak-pcm-*")
	if err != nil {
		return "", err
	}
	defer cleanupFiles(raw)

	decode := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-xerror",
		"-protocol_whitelist", "file,pipe", "-format_whitelist", "wav,ogg,flac,mp3,matroska,webm,mov,mp4,m4a,3gp,3g2,mj2",
		"-i", input, "-map", "0:a:0", "-t", fmt.Sprint(seconds),
		"-ac", "1", "-ar", "16000", "-c:a", "pcm_f32le", "-f", "f32le", "pipe:1")
	decode.Env = []string{"LANG=C"}
	decode.Stdout = raw
	if err := decode.Run(); err != nil {
		return "", fmt.Errorf("decode: %w", err)
	}
	if _, err := raw.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	transcribe := exec.CommandContext(ctx, t.binary, t.models[language], t.vad, language)
	transcribe.Env = []string{"LANG=C"}
	transcribe.Stdin = raw
	stdout, err := transcribe.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := transcribe.Start(); err != nil {
		return "", err
	}
	text, parseErr := readTinyASR(stdout)
	if parseErr != nil {
		cancel()
	}
	return text, errors.Join(parseErr, transcribe.Wait())
}

func readTinyASR(stdout io.Reader) (string, error) {
	const limit = 4 << 20
	output := &io.LimitedReader{R: stdout, N: limit + 1}
	decoder := json.NewDecoder(output)
	var text strings.Builder
	for {
		var segments []struct {
			Text string `json:"text"`
			Join bool   `json:"join"`
		}
		err := decoder.Decode(&segments)
		if output.N == 0 {
			return "", errors.New("TinyASR output exceeded its limit")
		}
		if errors.Is(err, io.EOF) {
			return strings.TrimSpace(text.String()), nil
		}
		if err != nil {
			return "", err
		}
		for _, segment := range segments {
			if text.Len() > 0 && !segment.Join {
				text.WriteByte(' ')
			}
			text.WriteString(segment.Text)
		}
	}
}
