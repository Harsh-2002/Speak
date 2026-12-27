package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log"
	"math"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Harsh-2002/Speak/frontend"
	gomanize "github.com/budhash/gomanize"
)

var contentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".woff2": "font/woff2",
	".txt":   "text/plain; charset=utf-8",
}

var allowedExtensions = map[string]bool{
	".webm": true,
	".m4a":  true,
	".mp4":  true,
	".mp3":  true,
	".wav":  true,
	".ogg":  true,
	".flac": true,
}

var cohereLanguages = map[string]bool{
	"en": true, "fr": true, "de": true, "it": true, "es": true, "pt": true,
	"el": true, "nl": true, "pl": true, "zh": true, "ja": true, "ko": true,
	"vi": true, "ar": true,
}

type mayaMode struct {
	Language string
	Style    string
}

func validCohereLanguage(language string) bool {
	return language == "" || language == "auto" || cohereLanguages[language]
}

func resolveMayaMode(language string) mayaMode {
	switch language {
	case "hinglish":
		return mayaMode{Language: "hi", Style: "style: mixed"}
	default:
		// Missing, legacy auto, hi, previously saved en, and incompatible
		// values use the documented Hindi/native mode. The proxy romanizes it.
		return mayaMode{Language: "hi", Style: "style: native"}
	}
}

func keyedTranscriptionHandler(asrURL, mayaURL string, client *http.Client, romanizer *gomanize.Gomanize) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "multipart/form-data required"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 20<<20)
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "audio is too large"})
			} else {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid multipart form"})
			}
			return
		}
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()

		model := strings.ToLower(strings.TrimSpace(r.FormValue("model")))
		if model == "" {
			model = "cohere"
		}
		language := strings.ToLower(strings.TrimSpace(r.FormValue("language")))
		responseFormat := strings.ToLower(strings.TrimSpace(r.FormValue("response_format")))
		if responseFormat == "" {
			responseFormat = "json"
		}

		targetURL := asrURL
		maya := false
		context := ""
		switch model {
		case "cohere":
			if !validCohereLanguage(language) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported language"})
				return
			}
		case "maya":
			if mayaURL == "" {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Maya is not available on this server; use Cohere."})
				return
			}
			targetURL = mayaURL
			maya = true
			switch language {
			case "", "auto", "hi":
				language, context = "hi", "style: native"
			case "hinglish":
				language, context = "hi", "style: mixed"
			case "en":
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Maya does not offer English; use model=cohere for English."})
				return
			default:
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Maya supports language=hinglish or hi"})
				return
			}
			if responseFormat != "json" && responseFormat != "text" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Maya supports response_format=json or text"})
				return
			}
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported model"})
			return
		}

		files := r.MultipartForm.File["file"]
		if len(files) == 0 || files[0] == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "audio file is required"})
			return
		}

		forward, err := os.CreateTemp("/tmp", "asr-keyed-*")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not stage audio"})
			return
		}
		defer cleanupFiles(forward)

		writer := multipart.NewWriter(forward)
		for key, values := range r.MultipartForm.Value {
			if key == "model" || key == "language" || key == "context" {
				continue
			}
			for _, value := range values {
				_ = writer.WriteField(key, value)
			}
		}
		if maya {
			_ = writer.WriteField("language", language)
			_ = writer.WriteField("context", context)
		} else if language != "" && language != "auto" {
			_ = writer.WriteField("language", language)
		}
		part, err := writer.CreateFormFile("file", files[0].Filename)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not prepare audio"})
			return
		}
		source, err := files[0].Open()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read audio"})
			return
		}
		_, copyErr := io.Copy(part, source)
		_ = source.Close()
		if copyErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read audio"})
			return
		}
		if err := writer.Close(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not prepare audio"})
			return
		}
		if _, err := forward.Seek(0, io.SeekStart); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not stage audio"})
			return
		}

		request, err := http.NewRequestWithContext(r.Context(), http.MethodPost, targetURL+"/v1/audio/transcriptions", forward)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not prepare request"})
			return
		}
		request.Header.Set("Content-Type", writer.FormDataContentType())
		if authorization := strings.TrimSpace(r.Header.Get("Authorization")); authorization != "" {
			request.Header.Set("Authorization", authorization)
		}
		response, err := client.Do(request)
		if err != nil {
			log.Printf("keyed transcription request error: %T", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "transcription engine unavailable"})
			return
		}
		defer response.Body.Close()

		w.Header().Set("Cache-Control", "no-store")
		if !maya || response.StatusCode < 200 || response.StatusCode >= 300 {
			w.Header().Set("Content-Type", response.Header.Get("Content-Type"))
			w.WriteHeader(response.StatusCode)
			_, _ = io.Copy(w, response.Body)
			return
		}

		body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "could not read the engine response"})
			return
		}
		if responseFormat == "text" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(response.StatusCode)
			_, _ = fmt.Fprint(w, romanizeMayaText(string(body), romanizer))
			return
		}
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "invalid engine response"})
			return
		}
		if text, ok := payload["text"].(string); ok {
			payload["text"] = romanizeMayaText(text, romanizer)
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not encode the response"})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(response.StatusCode)
		_, _ = w.Write(encoded)
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(body)
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func port() string {
	return env("PORT", "3000")
}

func maxUploadBytes() int64 {
	mb, err := strconv.Atoi(env("MAX_UPLOAD_MB", "70"))
	if err != nil || mb < 1 {
		mb = 70
	}
	return int64(mb) << 20
}

func envInt(key string, fallback, minimum int) int {
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || value < minimum {
		return fallback
	}
	return value
}

func maxAudioSeconds() int {
	return envInt("MAX_AUDIO_SECONDS", 600, 1)
}

func globalRequestsPerHour() int {
	return envInt("GLOBAL_REQUESTS_PER_HOUR", 60, 1)
}

func ffprobeNumber(path string, args ...string) (float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "ffprobe", args...)
	command.Stderr = io.Discard
	output, err := command.Output()
	if err != nil {
		return 0, err
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(string(output)), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
		return 0, errors.New("invalid audio duration")
	}
	return value, nil
}

func probePacketEnd(path string) (float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "ffprobe",
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "packet=pts_time,duration_time",
		"-of", "csv=p=0",
		path,
	)
	command.Stderr = io.Discard
	stdout, err := command.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := command.Start(); err != nil {
		return 0, err
	}
	end := 0.0
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), ",")
		if len(fields) == 0 {
			continue
		}
		pts, err := strconv.ParseFloat(strings.TrimSpace(fields[0]), 64)
		if err != nil {
			continue
		}
		stop := pts
		if len(fields) > 1 {
			if duration, err := strconv.ParseFloat(strings.TrimSpace(fields[1]), 64); err == nil && duration > 0 {
				stop += duration
			}
		}
		if stop > end {
			end = stop
		}
	}
	scanErr := scanner.Err()
	waitErr := command.Wait()
	if waitErr != nil {
		return 0, waitErr
	}
	if scanErr != nil {
		return 0, scanErr
	}
	if math.IsNaN(end) || math.IsInf(end, 0) || end <= 0 {
		return 0, errors.New("no audio packets")
	}
	return end, nil
}

func probeDuration(path string) (float64, error) {
	if duration, err := ffprobeNumber(path,
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		path,
	); err == nil {
		return duration, nil
	}
	if duration, err := ffprobeNumber(path,
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		path,
	); err == nil {
		return duration, nil
	}
	return probePacketEnd(path)
}

func newMayaRomanizer() *gomanize.Gomanize {
	options := gomanize.NewOptions()
	options.Lexicon = true
	options.Rerank = true
	options.SchwaModel = true
	engine, err := gomanize.NewWithOptions("hindi", options)
	if err != nil {
		log.Printf("Maya romanizer unavailable: %T", err)
		return nil
	}
	return engine
}

func hasDevanagari(text string) bool {
	for _, r := range text {
		if r >= '\u0900' && r <= '\u097F' {
			return true
		}
	}
	return false
}

func romanizeMayaText(text string, engine *gomanize.Gomanize) string {
	if engine == nil || !hasDevanagari(text) {
		return text
	}
	text = engine.Translit(text)
	text = strings.ReplaceAll(text, "॥", ".")
	text = strings.ReplaceAll(text, "।", ".")
	text = strings.Map(func(r rune) rune {
		if r >= '०' && r <= '९' {
			return '0' + (r - '०')
		}
		return r
	}, text)
	upperNext := true
	var builder strings.Builder
	for _, r := range text {
		if upperNext && unicode.IsLetter(r) {
			r = unicode.ToUpper(r)
			upperNext = false
		}
		builder.WriteRune(r)
		if r == '.' || r == '!' || r == '?' || r == '\n' {
			upperNext = true
		}
	}
	return builder.String()
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; "+
				"font-src 'self'; media-src 'self' blob:; connect-src 'self'; object-src 'none'; "+
				"base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "microphone=(self), camera=(), geolocation=(), payment=()")
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		next.ServeHTTP(w, r)
	})
}

func accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		status := sw.status
		if status == 0 {
			status = http.StatusOK
		}
		log.Printf("%s %s %d %s", r.Method, r.URL.Path, status, time.Since(start).Round(time.Millisecond))
	})
}

func requestHostname(r *http.Request) string {
	host := r.Host
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		host = parsed
	}
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

func requestScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
	if strings.EqualFold(proto, "https") {
		return "https"
	}
	return "http"
}

func defaultPort(scheme string) string {
	if scheme == "https" {
		return "443"
	}
	return "80"
}

func requestPort(r *http.Request) string {
	if _, port, err := net.SplitHostPort(r.Host); err == nil {
		return port
	}
	return defaultPort(requestScheme(r))
}

func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" || parsed.Scheme == "null" {
		return false
	}
	scheme := requestScheme(r)
	if parsed.Scheme != scheme {
		return false
	}
	if !strings.EqualFold(strings.TrimSuffix(parsed.Hostname(), "."), requestHostname(r)) {
		return false
	}
	originPort := parsed.Port()
	if originPort == "" {
		originPort = defaultPort(parsed.Scheme)
	}
	return originPort == requestPort(r)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func clientIP(r *http.Request) string {
	if forwarded := strings.TrimSpace(r.Header.Get("X-Real-IP")); forwarded != "" && net.ParseIP(forwarded) != nil {
		return forwarded
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

func acquire(ctx context.Context, slots chan struct{}, wait time.Duration) bool {
	select {
	case slots <- struct{}{}:
		return true
	default:
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case slots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	case <-timer.C:
		return false
	}
}

func release(slots chan struct{}) {
	select {
	case <-slots:
	default:
	}
}

type ipState struct {
	active int
	hits   []time.Time
}

type globalLimiter struct {
	mu    sync.Mutex
	hits  []time.Time
	limit int
}

func (g *globalLimiter) admit(now time.Time) (bool, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	cutoff := now.Add(-time.Hour)
	kept := g.hits[:0]
	for _, hit := range g.hits {
		if hit.After(cutoff) {
			kept = append(kept, hit)
		}
	}
	g.hits = kept
	if len(g.hits) >= g.limit {
		retry := int(g.hits[0].Add(time.Hour).Sub(now).Seconds()) + 1
		if retry < 1 {
			retry = 1
		}
		return false, retry
	}
	g.hits = append(g.hits, now)
	return true, 0
}

func (g *globalLimiter) current(now time.Time) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	cutoff := now.Add(-time.Hour)
	kept := g.hits[:0]
	for _, hit := range g.hits {
		if hit.After(cutoff) {
			kept = append(kept, hit)
		}
	}
	g.hits = kept
	return len(g.hits)
}

type minuteBucket struct {
	requests  int64
	completed int64
	failed    int64
	rejected  int64
}

type minutePoint struct {
	minute    int64
	requests  int64
	completed int64
	failed    int64
	rejected  int64
}

type telemetrySnapshot struct {
	requests       int64
	accepted       int64
	completed      int64
	failed         int64
	upstreamErrors int64
	rejects        map[string]int64
	successRate    float64
	perMinute      float64
	audioSeconds   float64
	avgAudio       float64
	longestAudio   float64
	clips          int64
	busySeconds    float64
	rtf            float64
	latencySamples int
	lastSuccess    time.Time
	queueP50       float64
	queueP95       float64
	processP50     float64
	processP95     float64
	totalP50       float64
	totalP95       float64
	series         []minutePoint
}

type telemetry struct {
	mu             sync.Mutex
	requests       int64
	accepted       int64
	completed      int64
	failed         int64
	upstreamErrors int64
	rejects        map[string]int64
	audioSeconds   float64
	busySeconds    float64
	longestAudio   float64
	clips          int64
	lastSuccess    time.Time
	queueSamples   []float64
	processSamples []float64
	totalSamples   []float64
	buckets        map[int64]*minuteBucket
}

func newTelemetry() *telemetry {
	return &telemetry{
		rejects: make(map[string]int64),
		buckets: make(map[int64]*minuteBucket),
	}
}

func (t *telemetry) bucket(now time.Time) *minuteBucket {
	key := now.Unix() / 60
	entry := t.buckets[key]
	if entry == nil {
		entry = &minuteBucket{}
		t.buckets[key] = entry
	}
	return entry
}

func (t *telemetry) request() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.requests++
	t.bucket(time.Now()).requests++
}

func (t *telemetry) reject(kind string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.rejects[kind]++
	t.bucket(time.Now()).rejected++
}

func (t *telemetry) accept() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.accepted++
}

func (t *telemetry) upstreamFailure() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.upstreamErrors++
}

func (t *telemetry) finish(ok bool, audioSeconds, queueMS, processMS, totalMS float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	bucket := t.bucket(now)
	if ok {
		t.completed++
		bucket.completed++
		t.audioSeconds += audioSeconds
		t.clips++
		if audioSeconds > t.longestAudio {
			t.longestAudio = audioSeconds
		}
		t.lastSuccess = now
	} else {
		t.failed++
		bucket.failed++
	}
	t.busySeconds += processMS / 1000
	t.queueSamples = addSample(t.queueSamples, queueMS)
	t.processSamples = addSample(t.processSamples, processMS)
	t.totalSamples = addSample(t.totalSamples, totalMS)
}

func addSample(samples []float64, value float64) []float64 {
	samples = append(samples, value)
	if len(samples) > 240 {
		samples = samples[len(samples)-240:]
	}
	return samples
}

func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	copied := append([]float64(nil), values...)
	sort.Float64s(copied)
	index := int(math.Ceil(p/100*float64(len(copied)))) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(copied) {
		index = len(copied) - 1
	}
	return copied[index]
}

func (t *telemetry) snapshot(now time.Time, uptime time.Duration, minutes int) telemetrySnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()

	cutoff := now.Unix()/60 - 120
	for key := range t.buckets {
		if key < cutoff {
			delete(t.buckets, key)
		}
	}

	snapshot := telemetrySnapshot{
		requests:       t.requests,
		accepted:       t.accepted,
		completed:      t.completed,
		failed:         t.failed,
		upstreamErrors: t.upstreamErrors,
		rejects:        make(map[string]int64, len(t.rejects)),
		audioSeconds:   t.audioSeconds,
		longestAudio:   t.longestAudio,
		clips:          t.clips,
		busySeconds:    t.busySeconds,
		lastSuccess:    t.lastSuccess,
		queueP50:       percentile(t.queueSamples, 50),
		queueP95:       percentile(t.queueSamples, 95),
		processP50:     percentile(t.processSamples, 50),
		processP95:     percentile(t.processSamples, 95),
		totalP50:       percentile(t.totalSamples, 50),
		totalP95:       percentile(t.totalSamples, 95),
	}
	for key, value := range t.rejects {
		snapshot.rejects[key] = value
	}
	finished := snapshot.completed + snapshot.failed
	if finished > 0 {
		snapshot.successRate = float64(snapshot.completed) / float64(finished) * 100
	}
	if snapshot.clips > 0 {
		snapshot.avgAudio = snapshot.audioSeconds / float64(snapshot.clips)
	}
	if snapshot.busySeconds > 0 {
		snapshot.rtf = snapshot.audioSeconds / snapshot.busySeconds
	}
	snapshot.latencySamples = len(t.totalSamples)
	if uptime > 0 {
		snapshot.perMinute = float64(snapshot.requests) / math.Max(uptime.Minutes(), 1)
	}
	nowMinute := now.Unix() / 60
	start := nowMinute - int64(minutes) + 1
	for key := start; key <= nowMinute; key++ {
		entry := t.buckets[key]
		point := minutePoint{minute: key * 60}
		if entry != nil {
			point.requests = entry.requests
			point.completed = entry.completed
			point.failed = entry.failed
			point.rejected = entry.rejected
		}
		snapshot.series = append(snapshot.series, point)
	}
	return snapshot
}

type processResource struct {
	cpuPercent float64
	rssBytes   int64
	threads    int
}

type resourceSnapshot struct {
	containerCPUPercent float64
	containerMemory     int64
	containerLimit      int64
	engine              processResource
	ui                  processResource
	engineReady         bool
	engineHealthMS      float64
	updatedAt           time.Time
}

type procSample struct {
	cpuTicks uint64
	rssBytes int64
	threads  int
}

type resourceMonitor struct {
	mu              sync.Mutex
	sample          resourceSnapshot
	asrURL          string
	client          *http.Client
	lastAt          time.Time
	lastCPU         uint64
	lastEnginePID   int
	lastEngineTicks uint64
	lastUIPID       int
	lastUITicks     uint64
	tick            int
}

func (m *resourceMonitor) run() {
	m.client = &http.Client{Timeout: 2 * time.Second}
	m.sampleOnce(time.Now(), true)
	ticker := time.NewTicker(2 * time.Second)
	for now := range ticker.C {
		m.tick++
		m.sampleOnce(now, m.tick%4 == 0)
	}
}

func (m *resourceMonitor) sampleOnce(now time.Time, checkHealth bool) {
	containerMemory, containerLimit := readCgroupMemory()
	containerCPU, _ := readCgroupCPU()
	enginePID, uiPID := findProcessPIDs()
	engine, engineOK := readProcessSample(enginePID)
	ui, uiOK := readProcessSample(uiPID)

	elapsed := now.Sub(m.lastAt).Seconds()
	containerPercent := 0.0
	if !m.lastAt.IsZero() && elapsed > 0 && containerCPU >= m.lastCPU {
		containerPercent = float64(containerCPU-m.lastCPU) / (elapsed * 1e4)
	}
	enginePercent := 0.0
	if engineOK && enginePID == m.lastEnginePID && elapsed > 0 && engine.cpuTicks >= m.lastEngineTicks {
		enginePercent = float64(engine.cpuTicks-m.lastEngineTicks) / elapsed
	}
	uiPercent := 0.0
	if uiOK && uiPID == m.lastUIPID && elapsed > 0 && ui.cpuTicks >= m.lastUITicks {
		uiPercent = float64(ui.cpuTicks-m.lastUITicks) / elapsed
	}

	m.lastAt = now
	m.lastCPU = containerCPU
	m.lastEnginePID = enginePID
	m.lastEngineTicks = engine.cpuTicks
	m.lastUIPID = uiPID
	m.lastUITicks = ui.cpuTicks

	m.mu.Lock()
	previousReady := m.sample.engineReady
	previousHealth := m.sample.engineHealthMS
	m.mu.Unlock()

	snapshot := resourceSnapshot{
		containerCPUPercent: containerPercent,
		containerMemory:     containerMemory,
		containerLimit:      containerLimit,
		engine: processResource{
			cpuPercent: enginePercent,
			rssBytes:   engine.rssBytes,
			threads:    engine.threads,
		},
		ui: processResource{
			cpuPercent: uiPercent,
			rssBytes:   ui.rssBytes,
			threads:    ui.threads,
		},
		engineReady:    previousReady,
		engineHealthMS: previousHealth,
		updatedAt:      now,
	}
	if checkHealth {
		snapshot.engineReady, snapshot.engineHealthMS = m.checkEngineHealth()
	}

	m.mu.Lock()
	m.sample = snapshot
	m.mu.Unlock()
}

func (m *resourceMonitor) checkEngineHealth() (bool, float64) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, m.asrURL+"/health", nil)
	if err != nil {
		return false, 0
	}
	start := time.Now()
	response, err := m.client.Do(request)
	if err != nil {
		return false, 0
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	return response.StatusCode == http.StatusOK, float64(time.Since(start).Microseconds()) / 1000
}

func (m *resourceMonitor) snapshot() resourceSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sample
}

func readCgroupMemory() (int64, int64) {
	used, _ := readIntFile("/sys/fs/cgroup/memory.current")
	if used == 0 {
		used, _ = readIntFile("/sys/fs/cgroup/memory/memory.usage_in_bytes")
	}
	limit, ok := readIntFile("/sys/fs/cgroup/memory.max")
	if !ok || limit <= 0 {
		limit, _ = readIntFile("/sys/fs/cgroup/memory/memory.limit_in_bytes")
	}
	if limit > 1<<60 {
		limit = 0
	}
	return used, limit
}

func readCgroupCPU() (uint64, bool) {
	data, err := os.ReadFile("/sys/fs/cgroup/cpu.stat")
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "usage_usec" {
			value, err := strconv.ParseUint(fields[1], 10, 64)
			return value, err == nil
		}
	}
	return 0, false
}

func readIntFile(path string) (int64, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	value, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	return value, err == nil
}

func findProcessPIDs() (int, int) {
	engine, ui := 0, 0
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, 0
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		command, err := os.ReadFile("/proc/" + entry.Name() + "/cmdline")
		if err != nil {
			continue
		}
		line := strings.ReplaceAll(string(command), "\x00", " ")
		if strings.Contains(line, "/opt/crispasr/crispasr") {
			engine = pid
		}
		if strings.Contains(line, "/opt/speak/speak") {
			ui = pid
		}
	}
	return engine, ui
}

func readProcessSample(pid int) (procSample, bool) {
	if pid <= 0 {
		return procSample{}, false
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return procSample{}, false
	}
	text := string(data)
	close := strings.LastIndex(text, ")")
	if close < 0 {
		return procSample{}, false
	}
	fields := strings.Fields(text[close+1:])
	if len(fields) < 22 {
		return procSample{}, false
	}
	utime, err := strconv.ParseUint(fields[11], 10, 64)
	if err != nil {
		return procSample{}, false
	}
	stime, err := strconv.ParseUint(fields[12], 10, 64)
	if err != nil {
		return procSample{}, false
	}
	threads, _ := strconv.Atoi(fields[17])
	rssPages, _ := strconv.ParseInt(fields[21], 10, 64)
	return procSample{
		cpuTicks: utime + stime,
		rssBytes: rssPages * int64(os.Getpagesize()),
		threads:  threads,
	}, true
}

type queueTracker struct {
	mu      sync.Mutex
	waiting []string
	active  string
}

func (q *queueTracker) enqueue(id string) {
	if id == "" {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, waiting := range q.waiting {
		if waiting == id {
			return
		}
	}
	q.waiting = append(q.waiting, id)
}

func (q *queueTracker) start(id string) {
	if id == "" {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for index, waiting := range q.waiting {
		if waiting == id {
			q.waiting = append(q.waiting[:index], q.waiting[index+1:]...)
			break
		}
	}
	q.active = id
}

func (q *queueTracker) snapshot() (bool, int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.active != "", len(q.waiting)
}

func (q *queueTracker) finish(id string) {
	if id == "" {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.active == id {
		q.active = ""
	}
	for index, waiting := range q.waiting {
		if waiting == id {
			q.waiting = append(q.waiting[:index], q.waiting[index+1:]...)
			return
		}
	}
}

func (q *queueTracker) status(id string) (string, int, int, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if id == "" {
		return "", 0, 0, false
	}
	if q.active == id {
		return "processing", 0, len(q.waiting), true
	}
	ahead := 0
	if q.active != "" {
		ahead = 1
	}
	for index, waiting := range q.waiting {
		if waiting == id {
			return "queued", ahead + index, len(q.waiting), true
		}
	}
	return "", 0, len(q.waiting), false
}

func admitIP(states map[string]*ipState, mu *sync.Mutex, ip string) (bool, int) {
	mu.Lock()
	defer mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-time.Hour)
	state := states[ip]
	if state == nil {
		state = &ipState{}
		states[ip] = state
	}
	kept := state.hits[:0]
	for _, hit := range state.hits {
		if hit.After(cutoff) {
			kept = append(kept, hit)
		}
	}
	state.hits = kept
	if state.active > 0 || len(state.hits) >= 6 {
		return false, 60
	}
	state.active++
	state.hits = append(state.hits, now)
	return true, 0
}

func releaseIP(states map[string]*ipState, mu *sync.Mutex, ip string) {
	mu.Lock()
	defer mu.Unlock()
	if state := states[ip]; state != nil {
		if state.active > 0 {
			state.active--
		}
		if state.active == 0 && len(state.hits) == 0 {
			delete(states, ip)
		}
	}
}

func cleanupFiles(files ...*os.File) {
	for _, file := range files {
		if file == nil {
			continue
		}
		name := file.Name()
		_ = file.Close()
		_ = os.Remove(name)
	}
}

func staticHandler(w http.ResponseWriter, r *http.Request, speechConfig string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	name := path.Clean(r.URL.Path)
	if name == "/" {
		name = "/index.html"
	}
	if strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	extension := strings.ToLower(path.Ext(name))
	contentType, ok := contentTypes[extension]
	if !ok {
		http.NotFound(w, r)
		return
	}

	body, err := fs.ReadFile(frontend.Assets, strings.TrimPrefix(name, "/"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if name == "/index.html" {
		body = []byte(strings.Replace(string(body), `data-speech="{}"`, `data-speech="`+speechConfig+`"`, 1))
	}

	w.Header().Set("Content-Type", contentType)
	switch extension {
	case ".woff2":
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	case ".png":
		w.Header().Set("Cache-Control", "public, max-age=86400")
	default:
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func newServer(asrURL, mayaURL, apiKey string) *http.Server {
	tiny := loadTinyASR(env("SPEAK_TINYASR_BINARY", "/opt/speak/tinyasr-transcribe"),
		env("SPEAK_TINYASR_MODELS", "/models/tinyasr"))
	client := &http.Client{
		Timeout: 15 * time.Minute,
		Transport: &http.Transport{
			MaxIdleConns:        8,
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     90 * time.Second,
		},
	}

	uploadSlots := make(chan struct{}, 2)
	workerSlot := make(chan struct{}, 1)
	queueSlots := make(chan struct{}, 6)
	var ipMu sync.Mutex
	ipStates := make(map[string]*ipState)
	tracker := &queueTracker{}
	global := &globalLimiter{limit: globalRequestsPerHour()}
	started := time.Now()
	stats := newTelemetry()
	resources := &resourceMonitor{asrURL: asrURL}
	mayaRomanizer := newMayaRomanizer()
	const crispBinary = "/opt/crispasr/crispasr"
	speech := struct {
		TinyASRLanguages []string `json:"tinyASRLanguages,omitempty"`
		LiveModels       []string `json:"liveModels,omitempty"`
	}{}
	if tiny != nil {
		speech.TinyASRLanguages = tiny.codes
		speech.LiveModels = append(speech.LiveModels, "tinyasr")
	}
	crispLive := tinyASRFilePresent(crispBinary)
	if crispLive && asrURL != "" {
		speech.LiveModels = append(speech.LiveModels, "cohere")
	}
	mayaLive := crispLive && mayaURL != "" && env("SPEAK_LIVE_MAYA", "true") == "true"
	if mayaLive {
		speech.LiveModels = append(speech.LiveModels, "maya")
	}
	speechJSON, _ := json.Marshal(speech)
	speechConfig := html.EscapeString(string(speechJSON))
	go resources.run()

	mux := http.NewServeMux()
	keyed := keyedTranscriptionHandler(asrURL, mayaURL, client, mayaRomanizer)
	mux.HandleFunc("/v1/transcribe", keyed)
	mux.HandleFunc("/api/live", liveHandler(func(r *http.Request) (liveSource, bool) {
		model := r.URL.Query().Get("model")
		language := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("language")))
		switch model {
		case "tinyasr":
			if tiny != nil && tiny.models[language] != "" {
				return liveSource{
					command: tiny.binary,
					args:    []string{tiny.models[language], tiny.vad, language, "--live"},
					events:  tinyASRLiveEvents(),
				}, true
			}
		case "cohere":
			if crispLive && asrURL != "" && validCohereLanguage(language) {
				return crispLiveSource(crispBinary, model, language, nil), true
			}
		case "maya":
			if mayaLive && (language == "hi" || language == "hinglish") {
				return crispLiveSource(crispBinary, model, language, mayaRomanizer), true
			}
		}
		return liveSource{}, false
	}))
	mux.HandleFunc("/api/live-audio.js", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/live-audio.js"
		staticHandler(w, r, speechConfig)
	})
	statsHandler := func(internal bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", "GET")
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
				return
			}
			now := time.Now()
			uptime := now.Sub(started)
			snapshot := stats.snapshot(now, uptime, 30)
			resourceSnapshot := resources.snapshot()
			active, waiting := tracker.snapshot()
			status := "ok"
			if !resourceSnapshot.engineReady {
				status = "degraded"
			} else if waiting >= 4 {
				status = "busy"
			}
			workerUtilization := 0.0
			if uptime > 0 {
				workerUtilization = math.Min(100, snapshot.busySeconds/uptime.Seconds()*100)
			}
			rejects := map[string]int64{
				"invalid":      snapshot.rejects["invalid"],
				"too_large":    snapshot.rejects["too_large"],
				"busy":         snapshot.rejects["busy"],
				"queue_full":   snapshot.rejects["queue_full"],
				"ip_limit":     snapshot.rejects["ip_limit"],
				"global_limit": snapshot.rejects["global_limit"],
				"duration":     snapshot.rejects["duration"],
				"probe_failed": snapshot.rejects["probe_failed"],
			}
			series := make([]map[string]any, 0, len(snapshot.series))
			for _, point := range snapshot.series {
				series = append(series, map[string]any{
					"minute":    point.minute,
					"requests":  point.requests,
					"completed": point.completed,
					"failed":    point.failed,
					"rejected":  point.rejected,
				})
			}
			lastSuccess := ""
			if !snapshot.lastSuccess.IsZero() {
				lastSuccess = snapshot.lastSuccess.UTC().Format(time.RFC3339)
			}
			resourcesUpdated := ""
			if !resourceSnapshot.updatedAt.IsZero() {
				resourcesUpdated = resourceSnapshot.updatedAt.UTC().Format(time.RFC3339)
			}
			payload := map[string]any{
				"generated_at":          now.UTC().Format(time.RFC3339),
				"status":                status,
				"version":               env("APP_VERSION", "dev"),
				"uptime_seconds":        int(uptime.Seconds()),
				"since":                 "service start",
				"global_used_last_hour": global.current(now),
				"engine": map[string]any{
					"ready":     resourceSnapshot.engineReady,
					"health_ms": resourceSnapshot.engineHealthMS,
				},
				"queue": map[string]any{
					"active":  active,
					"waiting": waiting,
				},
				"worker": map[string]any{
					"slots":           cap(workerSlot),
					"utilization_pct": workerUtilization,
				},
				"requests": map[string]any{
					"total":            snapshot.requests,
					"accepted":         snapshot.accepted,
					"completed":        snapshot.completed,
					"failed":           snapshot.failed,
					"upstream_errors":  snapshot.upstreamErrors,
					"success_rate_pct": snapshot.successRate,
					"per_minute":       snapshot.perMinute,
					"rejected":         rejects,
				},
				"latency": map[string]any{
					"queue_ms":      map[string]float64{"p50": snapshot.queueP50, "p95": snapshot.queueP95},
					"processing_ms": map[string]float64{"p50": snapshot.processP50, "p95": snapshot.processP95},
					"end_to_end_ms": map[string]float64{"p50": snapshot.totalP50, "p95": snapshot.totalP95},
					"rtf":           snapshot.rtf,
					"samples":       snapshot.latencySamples,
				},
				"audio": map[string]any{
					"clips":           snapshot.clips,
					"minutes":         snapshot.audioSeconds / 60,
					"avg_seconds":     snapshot.avgAudio,
					"longest_seconds": snapshot.longestAudio,
				},
				"resources": map[string]any{
					"container": map[string]any{
						"cpu_percent":     resourceSnapshot.containerCPUPercent,
						"memory_mb":       float64(resourceSnapshot.containerMemory) / (1 << 20),
						"memory_limit_mb": float64(resourceSnapshot.containerLimit) / (1 << 20),
					},
					"updated_at": resourcesUpdated,
				},
				"series":          series,
				"last_success_at": lastSuccess,
			}
			if internal {
				payload["model"] = map[string]any{
					"name":          "cohere-transcribe-2.0-nano",
					"backend":       "cohere_v2",
					"quantization":  "Q4_K",
					"threads":       4,
					"vad":           true,
					"chunk_seconds": 35,
					"languages":     14,
				}
				payload["limits"] = map[string]int{
					"max_upload_mb":     64,
					"max_audio_seconds": maxAudioSeconds(),
					"ip_per_hour":       6,
					"global_per_hour":   global.limit,
					"queue_slots":       cap(queueSlots),
					"worker_slots":      cap(workerSlot),
				}
				payload["resources"].(map[string]any)["engine"] = map[string]any{
					"cpu_percent": resourceSnapshot.engine.cpuPercent,
					"rss_mb":      float64(resourceSnapshot.engine.rssBytes) / (1 << 20),
					"threads":     resourceSnapshot.engine.threads,
				}
				payload["resources"].(map[string]any)["ui"] = map[string]any{
					"cpu_percent": resourceSnapshot.ui.cpuPercent,
					"rss_mb":      float64(resourceSnapshot.ui.rssBytes) / (1 << 20),
					"threads":     resourceSnapshot.ui.threads,
				}
			}
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusOK, payload)
		}
	}
	mux.HandleFunc("/api/stats", statsHandler(false))
	mux.HandleFunc("/internal/stats", statsHandler(true))

	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		for _, upstream := range []string{asrURL, mayaURL} {
			if upstream == "" {
				continue
			}
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, upstream+"/health", nil)
			if err != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
				return
			}
			response, err := client.Do(request)
			if err != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
				return
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
			_ = response.Body.Close()
			if response.StatusCode != http.StatusOK {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	mux.HandleFunc("/api/queue/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/api/queue/")
		if id == "" || len(id) > 80 || strings.ContainsAny(id, "/?#") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid job id"})
			return
		}
		state, ahead, depth, ok := tracker.status(id)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"state": "unknown"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"state":    state,
			"position": ahead,
			"depth":    depth,
		})
	})

	mux.HandleFunc("/api/transcribe", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if !sameOrigin(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-origin request refused"})
			return
		}
		if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "multipart/form-data required"})
			return
		}
		requestStarted := time.Now()
		stats.request()

		limit := maxUploadBytes()
		if r.ContentLength > limit {
			stats.reject("too_large")
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "audio is too large"})
			return
		}
		if allowed, retry := global.admit(time.Now()); !allowed {
			stats.reject("global_limit")
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "the hourly service limit has been reached; try again later"})
			return
		}

		ip := clientIP(r)
		if allowed, retry := admitIP(ipStates, &ipMu, ip); !allowed {
			stats.reject("ip_limit")
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many requests; try again later"})
			return
		}
		defer releaseIP(ipStates, &ipMu, ip)

		select {
		case queueSlots <- struct{}{}:
			defer release(queueSlots)
		default:
			stats.reject("queue_full")
			w.Header().Set("Retry-After", "30")
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the queue is full; try again"})
			return
		}
		if !acquire(r.Context(), uploadSlots, 30*time.Second) {
			stats.reject("busy")
			w.Header().Set("Retry-After", "30")
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the service is busy; try again"})
			return
		}
		uploadHeld := true
		defer func() {
			if uploadHeld {
				release(uploadSlots)
			}
		}()

		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				stats.reject("too_large")
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "audio is too large"})
				return
			}
			stats.reject("invalid")
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid upload"})
			return
		}
		defer r.MultipartForm.RemoveAll()

		file, header, err := r.FormFile("file")
		if err != nil {
			stats.reject("invalid")
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "audio file is required"})
			return
		}
		defer file.Close()

		extension := strings.ToLower(filepath.Ext(header.Filename))
		if !allowedExtensions[extension] {
			stats.reject("invalid")
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "unsupported audio format"})
			return
		}

		vad := true
		if raw := strings.TrimSpace(r.FormValue("vad")); raw != "" {
			parsed, err := strconv.ParseBool(raw)
			if err != nil {
				stats.reject("invalid")
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid vad value"})
				return
			}
			vad = parsed
		}

		language := strings.ToLower(strings.TrimSpace(r.FormValue("language")))
		model := strings.ToLower(strings.TrimSpace(r.FormValue("model")))
		if model == "" {
			model = "cohere"
		}
		targetURL := asrURL
		maya := mayaMode{}
		switch model {
		case "cohere":
			if !validCohereLanguage(language) {
				stats.reject("invalid")
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported language"})
				return
			}
		case "maya":
			if mayaURL == "" {
				stats.reject("unavailable")
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Maya is not available on this server; choose Cohere Nano."})
				return
			}
			targetURL = mayaURL
			maya = resolveMayaMode(language)
		case "tinyasr":
			if tiny == nil {
				stats.reject("unavailable")
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TinyASR is not available; choose another model."})
				return
			}
			if language == "" {
				language = tiny.defaultLanguage()
			}
			if tiny.models[language] == "" || !vad {
				stats.reject("invalid")
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Choose a supported TinyASR language and leave silence detection on."})
				return
			}
		default:
			stats.reject("invalid")
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported model"})
			return
		}

		incoming, err := os.CreateTemp("/tmp", "asr-in-*")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not stage audio"})
			return
		}
		forward, _ := os.CreateTemp("/tmp", "asr-forward-*")
		defer cleanupFiles(incoming, forward)
		if _, err := io.Copy(incoming, file); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read audio"})
			return
		}
		if _, err := incoming.Seek(0, io.SeekStart); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not stage audio"})
			return
		}
		duration, err := probeDuration(incoming.Name())
		if err != nil {
			stats.reject("probe_failed")
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "could not read the audio duration"})
			return
		}
		maxSeconds := maxAudioSeconds()
		if duration > float64(maxSeconds)+5 {
			stats.reject("duration")
			log.Printf("duration rejected: %.1fs (limit %ds)", duration, maxSeconds)
			w.Header().Set("X-Max-Audio-Seconds", strconv.Itoa(maxSeconds))
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"error":       "audio exceeds the " + strconv.Itoa(maxSeconds/60) + " minute limit",
				"max_seconds": maxSeconds,
			})
			return
		}
		if forward == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not stage audio"})
			return
		}

		writer := multipart.NewWriter(forward)
		part, err := writer.CreateFormFile("file", "audio"+extension)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not prepare audio"})
			return
		}
		if _, err := io.Copy(part, incoming); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read audio"})
			return
		}
		_ = writer.WriteField("vad", strconv.FormatBool(vad))
		if model == "maya" {
			_ = writer.WriteField("language", maya.Language)
			_ = writer.WriteField("context", maya.Style)
		} else if language != "" && language != "auto" {
			_ = writer.WriteField("language", language)
		}
		_ = writer.WriteField("response_format", "json")
		if err := writer.Close(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not prepare audio"})
			return
		}
		if _, err := forward.Seek(0, io.SeekStart); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not prepare audio"})
			return
		}
		info, err := forward.Stat()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not prepare audio"})
			return
		}

		jobID := strings.TrimSpace(r.Header.Get("X-Job-Id"))
		if len(jobID) > 80 || strings.ContainsAny(jobID, "/?#") {
			jobID = ""
		}
		queueStart := time.Now()
		tracker.enqueue(jobID)
		defer tracker.finish(jobID)
		if _, waiting := tracker.snapshot(); waiting >= 5 {
			log.Printf("queue pressure: %d waiting", waiting)
		}

		release(uploadSlots)
		uploadHeld = false
		if !acquire(r.Context(), workerSlot, 8*time.Minute) {
			stats.reject("queue_full")
			w.Header().Set("Retry-After", "60")
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the queue is full; try again"})
			return
		}
		tracker.start(jobID)
		stats.accept()
		defer release(workerSlot)
		processStart := time.Now()
		queueWait := processStart.Sub(queueStart)
		ok := false
		defer func() {
			stats.finish(ok, duration, queueWait.Seconds()*1000,
				time.Since(processStart).Seconds()*1000,
				time.Since(requestStarted).Seconds()*1000)
		}()
		if model == "tinyasr" {
			text, err := tiny.transcribe(r.Context(), language, incoming.Name(), maxSeconds+5)
			if err != nil {
				stats.upstreamFailure()
				log.Printf("TinyASR transcription failed: %T", err)
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "TinyASR could not transcribe this audio. Try again or choose another model."})
				return
			}
			ok = true
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusOK, map[string]string{"text": text})
			return
		}

		request, err := http.NewRequestWithContext(r.Context(), http.MethodPost, targetURL+"/v1/audio/transcriptions", forward)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "upstream request failed"})
			return
		}
		request.Header.Set("Content-Type", writer.FormDataContentType())
		request.Header.Set("Authorization", "Bearer "+apiKey)
		request.ContentLength = info.Size()

		response, err := client.Do(request)
		if err != nil {
			stats.upstreamFailure()
			log.Printf("transcription upstream error (%s): %T", model, err)
			message := "transcription service unavailable"
			if model == "maya" {
				message = "Maya is unavailable; choose Cohere Nano or try again."
			}
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": message})
			return
		}
		defer response.Body.Close()
		if response.StatusCode >= 500 {
			stats.upstreamFailure()
		}
		ok = response.StatusCode >= 200 && response.StatusCode < 300

		w.Header().Set("Content-Type", response.Header.Get("Content-Type"))
		w.Header().Set("Cache-Control", "no-store")
		if model == "maya" && response.StatusCode >= 200 && response.StatusCode < 300 {
			body, readErr := io.ReadAll(io.LimitReader(response.Body, 8<<20))
			if readErr == nil {
				var payload map[string]any
				if json.Unmarshal(body, &payload) == nil {
					if text, ok := payload["text"].(string); ok {
						payload["text"] = romanizeMayaText(text, mayaRomanizer)
						if encoded, err := json.Marshal(payload); err == nil {
							body = encoded
						}
					}
				}
			}
			w.WriteHeader(response.StatusCode)
			_, _ = w.Write(body)
			return
		}
		w.WriteHeader(response.StatusCode)
		_, _ = io.Copy(w, response.Body)
	})

	mux.HandleFunc("/stats", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		r.URL.Path = "/stats.html"
		staticHandler(w, r, speechConfig)
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		staticHandler(w, r, speechConfig)
	})

	return &http.Server{
		Addr:              ":" + port(),
		Handler:           securityHeaders(accessLog(mux)),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Minute,
		WriteTimeout:      15 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
}

func healthcheck() int {
	url := "http://127.0.0.1:" + port() + "/api/health"
	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Get(url)
	if err != nil {
		return 1
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--healthcheck" {
		os.Exit(healthcheck())
	}

	apiKey := strings.TrimSpace(os.Getenv("ASR_API_KEY"))
	if apiKey == "" {
		log.Fatal("ASR_API_KEY is required")
	}
	asrURL := strings.TrimRight(env("ASR_URL", "http://127.0.0.1:8080"), "/")
	mayaURL := strings.TrimRight(env("MAYA_URL", ""), "/")

	server := newServer(asrURL, mayaURL, apiKey)
	voice, err := voiceFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	if voice != nil {
		mux := http.NewServeMux()
		mux.HandleFunc("/v1/voice/requests", voice.submit)
		mux.Handle("/", server.Handler)
		server.Handler = mux
		go voice.run(context.Background())
	}
	log.Printf("speak listening on %s with backend %s", server.Addr, asrURL)
	log.Fatal(server.ListenAndServe())
}
