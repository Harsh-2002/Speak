package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var voiceID = regexp.MustCompile(`^[A-Za-z0-9-]{16,64}$`)
var voiceSessionID = regexp.MustCompile(`^ses_[A-Za-z0-9]+$`)

type voiceJob struct {
	ID               string    `json:"id"`
	Text             string    `json:"text"`
	Digest           string    `json:"digest"`
	Accepted         time.Time `json:"accepted"`
	Session          string    `json:"session,omitempty"`
	Attempted        bool      `json:"attempted,omitempty"`
	Submitted        bool      `json:"submitted,omitempty"`
	ApprovalNotified bool      `json:"approval_notified,omitempty"`
	Result           string    `json:"result,omitempty"`
	Notified         time.Time `json:"notified,omitzero"`
}

type voiceRelay struct {
	dir, key, server, session, serverAuth, pushURL, pushToken string
	homeURL, homeToken, phoneService                          string
	operatorSession                                           string
	envTemplate                                               *voiceSessionTemplate
	client                                                    *http.Client
	wake                                                      chan struct{}
	mu                                                        sync.Mutex
	sessionMu                                                 sync.Mutex
	sessionState                                              voiceSessionState
}

func voiceFromEnv() (*voiceRelay, error) {
	key := os.Getenv("SPEAK_VOICE_KEY")
	if key == "" {
		return nil, nil
	}
	v := &voiceRelay{
		key: key, dir: os.Getenv("SPEAK_VOICE_STATE_DIR"),
		server:          strings.TrimRight(os.Getenv("SPEAK_VOICE_OPENCODE_URL"), "/"),
		session:         os.Getenv("SPEAK_VOICE_SESSION"),
		operatorSession: os.Getenv("SPEAK_VOICE_SESSION"),
		serverAuth:      os.Getenv("SPEAK_VOICE_OPENCODE_AUTH"),
		pushURL:         os.Getenv("SPEAK_VOICE_PUSH_URL"),
		pushToken:       os.Getenv("SPEAK_VOICE_PUSH_TOKEN"),
		homeURL:         strings.TrimRight(os.Getenv("SPEAK_VOICE_HOME_URL"), "/"),
		homeToken:       os.Getenv("SPEAK_VOICE_HOME_TOKEN"),
		phoneService:    os.Getenv("SPEAK_VOICE_PHONE_SERVICE"),
		envTemplate:     voiceTemplateFromEnv(),
		client: &http.Client{
			Timeout:       95 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		wake: make(chan struct{}, 1),
	}
	if len(key) < 32 || !filepath.IsAbs(v.dir) || !voiceSessionID.MatchString(v.session) {
		return nil, errors.New("invalid voice relay key, state directory or session")
	}
	upstreams := []string{v.server}
	if v.homeURL != "" {
		if v.homeToken == "" || !regexp.MustCompile(`^mobile_app_[a-z0-9_]+$`).MatchString(v.phoneService) {
			return nil, errors.New("voice relay requires a Home Assistant token and a mobile app notification service")
		}
		upstreams = append(upstreams, v.homeURL)
	} else {
		if v.pushToken == "" {
			return nil, errors.New("voice relay requires a push token")
		}
		upstreams = append(upstreams, v.pushURL)
	}
	for _, value := range upstreams {
		u, err := url.Parse(value)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, errors.New("voice relay upstreams must be HTTPS URLs without credentials or query parameters")
		}
	}
	if err := os.MkdirAll(v.dir, 0700); err != nil {
		return nil, errors.New("cannot initialize voice relay state directory")
	}
	if err := v.initSessionState(); err != nil {
		return nil, err
	}
	return v, nil
}

func (v *voiceRelay) save(job voiceJob) error {
	tmp, err := os.CreateTemp(v.dir, ".job-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(job)
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(tmp.Name(), v.path(job.ID)); err != nil {
		return err
	}
	dir, err := os.Open(v.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (v *voiceRelay) path(id string) string { return filepath.Join(v.dir, id+".json") }

func (v *voiceRelay) jobs() ([]voiceJob, error) {
	files, err := os.ReadDir(v.dir)
	if err != nil {
		return nil, err
	}
	var jobs []voiceJob
	for _, file := range files {
		id := strings.TrimSuffix(file.Name(), ".json")
		if file.IsDir() || id == file.Name() || !voiceID.MatchString(id) {
			continue
		}
		data, err := os.ReadFile(v.path(id))
		var job voiceJob
		if err != nil || json.Unmarshal(data, &job) != nil || job.ID != id {
			return nil, errors.New("cannot read voice job state")
		}
		if !job.Notified.IsZero() && time.Since(job.Notified) > 24*time.Hour {
			if err := os.Remove(v.path(id)); err != nil {
				return nil, err
			}
			continue
		}
		jobs = append(jobs, job)
	}
	return jobs, nil
}

func (v *voiceRelay) submit(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+v.key)) != 1 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid voice key"})
		return
	}
	var input struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF ||
		!voiceID.MatchString(input.ID) || strings.TrimSpace(input.Text) == "" || len(input.Text) > 4000 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request id or transcript"})
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	sum := sha256.Sum256([]byte(input.Text))
	digest := hex.EncodeToString(sum[:])
	jobs, err := v.jobs()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "voice queue unavailable"})
		return
	}
	for _, job := range jobs {
		if job.ID != input.ID {
			continue
		}
		if job.Digest != digest {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "request id already used"})
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"id": input.ID, "status": "accepted"})
		return
	}
	if len(jobs) >= 128 {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "voice queue is full"})
		return
	}
	if err := v.save(voiceJob{ID: input.ID, Text: input.Text, Digest: digest, Accepted: time.Now()}); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "cannot persist voice request"})
		return
	}
	select {
	case v.wake <- struct{}{}:
	default:
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"id": input.ID, "status": "accepted"})
}

func (v *voiceRelay) run(ctx context.Context) {
	initialized := false
	for ctx.Err() == nil {
		if !initialized {
			if err := v.initializeSession(ctx); err != nil {
				if !isSessionNotFound(err) {
					log.Print("voice relay could not initialize Assistant session; will retry")
				}
				select {
				case <-time.After(15 * time.Second):
				case <-ctx.Done():
				}
				continue
			}
			initialized = true
		}
		v.mu.Lock()
		jobs, err := v.jobs()
		v.mu.Unlock()
		var oldest voiceJob
		for _, job := range jobs {
			if job.Notified.IsZero() && (oldest.ID == "" || job.Accepted.Before(oldest.Accepted)) {
				oldest = job
			}
		}
		if err == nil && oldest.ID == "" {
			select {
			case <-v.wake:
			case <-ctx.Done():
			}
			continue
		}
		if err == nil && v.process(ctx, oldest) == nil {
			continue
		}
		log.Print("voice relay could not finish a request; will retry")
		select {
		case <-time.After(15 * time.Second):
		case <-ctx.Done():
		}
	}
}

func (v *voiceRelay) checkpoint(job voiceJob) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.save(job)
}

func (v *voiceRelay) process(ctx context.Context, job voiceJob) error {
	if job.Result == "" {
		result, err := v.complete(ctx, &job)
		if errors.Is(err, errVoiceSessionDeleted) {
			result, err = voiceDeletedResult, nil
		}
		if err != nil {
			if job.Submitted && !job.ApprovalNotified && ctx.Err() == nil {
				session := job.Session
				if session == "" {
					session = v.activeSession()
				}
				var pending struct{ Data []json.RawMessage }
				endpoint := v.server + "/api/session/" + session + "/permission"
				if v.request(ctx, http.MethodGet, endpoint, v.serverAuth, nil, &pending) == nil && len(pending.Data) > 0 &&
					v.notify(ctx, "Approval needed. Open the Assistant chat to review the request.") == nil {
					job.ApprovalNotified = true
					if err := v.checkpoint(job); err != nil {
						return err
					}
				}
			}
			limit := 15 * time.Minute
			if job.Submitted {
				limit = 24 * time.Hour
			}
			if time.Since(job.Accepted) < limit || ctx.Err() != nil {
				return err
			}
			result = "Could not verify completion. Check the Assistant chat before repeating this request."
		}
		job.Result = result
		if err := v.checkpoint(job); err != nil {
			return err
		}
	}
	if err := v.notify(ctx, job.Result); err != nil {
		return err
	}
	job.Text, job.Result, job.Notified = "", "", time.Now()
	return v.checkpoint(job)
}

func (v *voiceRelay) notify(ctx context.Context, result string) error {
	message := plainNotification(result)
	endpoint, token, payload := v.pushURL, v.pushToken, []byte(message)
	if v.homeURL != "" {
		endpoint, token = v.homeURL+"/api/services/notify/"+v.phoneService, v.homeToken
		payload, _ = json.Marshal(map[string]string{"title": "Ask Lab", "message": message})
	}
	return v.request(ctx, http.MethodPost, endpoint, "Bearer "+token, payload, nil)
}

type voiceMessage struct {
	ID, Type, Outcome string
	Content           []struct{ Type, Text string }
}

func (v *voiceRelay) complete(ctx context.Context, job *voiceJob) (string, error) {
	id := "msg_voice_" + job.ID
	session := job.Session
	if session == "" {
		session = v.activeSession()
	}
	if !job.Submitted && time.Since(job.Accepted) < 15*time.Minute {
		retried := false
		for {
			if job.Session == "" {
				job.Session = session
			}
			fresh := !job.Attempted
			if fresh {
				job.Attempted = true
				if err := v.checkpoint(*job); err != nil {
					return "", err
				}
			}
			payload, _ := json.Marshal(map[string]string{"id": id, "text": job.Text, "delivery": "queue"})
			err := v.request(ctx, http.MethodPost, v.server+"/api/session/"+session+"/prompt", v.serverAuth, payload, nil)
			if err == nil {
				job.Submitted = true
				if err := v.checkpoint(*job); err != nil {
					return "", err
				}
				break
			}
			if !isSessionNotFound(err) {
				return "", err
			}
			if fresh && !retried {
				retried = true
				job.Attempted = false
				job.Session = ""
				if err := v.checkpoint(*job); err != nil {
					return "", err
				}
				if _, err := v.replaceSession(ctx, session); err != nil {
					return "", err
				}
				session = v.activeSession()
				continue
			}
			if _, err := v.replaceSession(ctx, session); err != nil {
				return "", err
			}
			return "", errVoiceSessionDeleted
		}
	}
	if job.Submitted {
		if err := v.request(ctx, http.MethodPost, v.server+"/api/experimental/session/"+session+"/wait", v.serverAuth, nil, nil); err != nil {
			if isSessionNotFound(err) {
				if _, repErr := v.replaceSession(ctx, session); repErr != nil {
					return "", repErr
				}
				return "", errVoiceSessionDeleted
			}
			return "", err
		}
	}
	var outcome, reply string
	query := "?limit=100&order=desc"
	for range 10 {
		var page struct {
			Data   []voiceMessage
			Cursor struct{ Next string }
		}
		if err := v.request(ctx, http.MethodGet, v.server+"/api/session/"+session+"/message"+query, v.serverAuth, nil, &page); err != nil {
			if isSessionNotFound(err) {
				if _, repErr := v.replaceSession(ctx, session); repErr != nil {
					return "", repErr
				}
				return "", errVoiceSessionDeleted
			}
			return "", err
		}
		for _, message := range page.Data {
			switch message.Type {
			case "idle":
				outcome, reply = message.Outcome, ""
			case "assistant":
				if outcome == "succeeded" && reply == "" {
					var parts []string
					for _, part := range message.Content {
						if part.Type == "text" && strings.TrimSpace(part.Text) != "" {
							parts = append(parts, strings.TrimSpace(part.Text))
						}
					}
					reply = strings.Join(parts, "\n")
				}
			case "user":
				if message.ID == id {
					switch outcome {
					case "succeeded":
						if reply == "" {
							return "Assistant finished. Open the chat for details.", nil
						}
						return reply, nil
					case "failed", "interrupted":
						return "Assistant did not finish the request. Open the chat for details.", nil
					}
				}
				outcome, reply = "", ""
			}
		}
		if page.Cursor.Next == "" {
			break
		}
		query = "?limit=100&cursor=" + url.QueryEscape(page.Cursor.Next)
	}
	return "", errors.New("voice request has no matching completed turn")
}

func (v *voiceRelay) request(ctx context.Context, method, endpoint, auth string, body []byte, result any) error {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if endpoint == v.pushURL {
		req.Header.Set("Content-Type", "text/plain; charset=utf-8")
		req.Header.Set("Title", "Ask Lab")
	} else if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errPayload struct {
			Tag     string `json:"_tag"`
			Message string `json:"message"`
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = json.Unmarshal(data, &errPayload)
		return &voiceHTTPError{StatusCode: resp.StatusCode, Tag: errPayload.Tag, Message: errPayload.Message}
	}
	if result != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(result)
	}
	_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return err
}
