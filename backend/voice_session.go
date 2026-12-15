package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const voiceDeletedResult = "The Assistant chat was deleted, so completion could not be verified. Use the new Assistant chat for a fresh request."

var errVoiceSessionDeleted = errors.New("voice session deleted")

type voiceHTTPError struct {
	StatusCode int
	Tag        string
	Message    string
}

func (e *voiceHTTPError) Error() string {
	if e.Message != "" {
		return "voice upstream rejected request: " + e.Message
	}
	if e.Tag != "" {
		return "voice upstream rejected request: " + e.Tag
	}
	return "voice upstream rejected request"
}

func isSessionNotFound(err error) bool {
	var he *voiceHTTPError
	return errors.As(err, &he) && he.StatusCode == http.StatusNotFound && he.Tag == "SessionNotFoundError"
}

type voiceModelRef struct {
	ID         string `json:"id"`
	ProviderID string `json:"providerID"`
	Variant    string `json:"variant,omitempty"`
}

type voiceLocation struct {
	Directory string `json:"directory"`
}

type voiceSessionTemplate struct {
	Title    string         `json:"title,omitempty"`
	Agent    string         `json:"agent,omitempty"`
	Model    *voiceModelRef `json:"model,omitempty"`
	Location *voiceLocation `json:"location,omitempty"`
}

type voiceSessionState struct {
	OperatorSession string                `json:"operator_session"`
	ActiveSession   string                `json:"active_session"`
	PendingSession  string                `json:"pending_session,omitempty"`
	Template        *voiceSessionTemplate `json:"template,omitempty"`
}

type voiceSessionResponse struct {
	Data struct {
		ID       string         `json:"id"`
		Title    string         `json:"title"`
		Agent    string         `json:"agent"`
		Model    *voiceModelRef `json:"model"`
		Location *voiceLocation `json:"location"`
	} `json:"data"`
}

type voiceSessionCreateRequest struct {
	ID       string         `json:"id"`
	Title    string         `json:"title"`
	Agent    string         `json:"agent,omitempty"`
	Model    *voiceModelRef `json:"model,omitempty"`
	Location *voiceLocation `json:"location"`
}

func voiceTemplateFromEnv() *voiceSessionTemplate {
	t := &voiceSessionTemplate{Title: "Assistant"}
	if agent := strings.TrimSpace(os.Getenv("SPEAK_VOICE_ASSISTANT_AGENT")); agent != "" {
		t.Agent = agent
	}
	provider := strings.TrimSpace(os.Getenv("SPEAK_VOICE_ASSISTANT_MODEL_PROVIDER"))
	modelID := strings.TrimSpace(os.Getenv("SPEAK_VOICE_ASSISTANT_MODEL_ID"))
	if provider != "" && modelID != "" {
		t.Model = &voiceModelRef{
			ID:         modelID,
			ProviderID: provider,
			Variant:    strings.TrimSpace(os.Getenv("SPEAK_VOICE_ASSISTANT_MODEL_VARIANT")),
		}
	}
	if directory := strings.TrimSpace(os.Getenv("SPEAK_VOICE_ASSISTANT_DIRECTORY")); directory != "" {
		t.Location = &voiceLocation{Directory: directory}
	}
	return t
}

func (v *voiceRelay) sessionStatePath() string {
	return filepath.Join(v.dir, "session.json")
}

func (v *voiceRelay) initSessionState() error {
	v.sessionMu.Lock()
	defer v.sessionMu.Unlock()
	state := voiceSessionState{}
	data, err := os.ReadFile(v.sessionStatePath())
	if err == nil {
		if json.Unmarshal(data, &state) != nil {
			return errors.New("cannot read voice session state")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return errors.New("cannot read voice session state")
	}
	changed := false
	if data == nil || state.OperatorSession != v.operatorSession {
		state = voiceSessionState{
			OperatorSession: v.operatorSession,
			ActiveSession:   v.session,
			Template:        v.envTemplate,
		}
		changed = true
	} else {
		if !voiceSessionID.MatchString(state.ActiveSession) {
			state.ActiveSession = v.operatorSession
			changed = true
		}
		if state.PendingSession != "" && !voiceSessionID.MatchString(state.PendingSession) {
			state.PendingSession = ""
			changed = true
		}
		if state.Template == nil && v.envTemplate != nil {
			state.Template = v.envTemplate
			changed = true
		}
	}
	v.sessionState = state
	v.session = state.ActiveSession
	if v.session == "" {
		v.session = v.operatorSession
	}
	if changed {
		return v.saveSessionStateLocked()
	}
	return nil
}

func (v *voiceRelay) saveSessionStateLocked() error {
	tmp, err := os.CreateTemp(v.dir, ".session-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(v.sessionState)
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
	if err := os.Rename(tmp.Name(), v.sessionStatePath()); err != nil {
		return err
	}
	dir, err := os.Open(v.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (v *voiceRelay) activeSession() string {
	v.sessionMu.Lock()
	defer v.sessionMu.Unlock()
	if v.session != "" {
		return v.session
	}
	if v.sessionState.ActiveSession != "" {
		return v.sessionState.ActiveSession
	}
	return v.operatorSession
}

func (v *voiceRelay) mergedTemplateLocked() *voiceSessionTemplate {
	var t voiceSessionTemplate
	if v.sessionState.Template != nil {
		t = *v.sessionState.Template
	}
	if v.envTemplate != nil {
		if t.Title == "" {
			t.Title = v.envTemplate.Title
		}
		if t.Agent == "" {
			t.Agent = v.envTemplate.Agent
		}
		if t.Model == nil && v.envTemplate.Model != nil {
			m := *v.envTemplate.Model
			t.Model = &m
		}
		if t.Location == nil && v.envTemplate.Location != nil {
			l := *v.envTemplate.Location
			t.Location = &l
		}
	}
	if t.Title == "" {
		t.Title = "Assistant"
	}
	if t.Location == nil || !filepath.IsAbs(t.Location.Directory) {
		return nil
	}
	return &t
}

func (v *voiceRelay) updateTemplate(session string, tmpl *voiceSessionTemplate) error {
	v.sessionMu.Lock()
	defer v.sessionMu.Unlock()
	if v.session != "" && v.session != session {
		return nil
	}
	if v.sessionState.OperatorSession == "" {
		v.sessionState.OperatorSession = v.operatorSession
	}
	if v.sessionState.ActiveSession == "" {
		v.sessionState.ActiveSession = session
	}
	v.sessionState.Template = tmpl
	return v.saveSessionStateLocked()
}

func (v *voiceRelay) fetchSessionTemplate(ctx context.Context, session string) error {
	var response voiceSessionResponse
	if err := v.request(ctx, http.MethodGet, v.server+"/api/session/"+session, v.serverAuth, nil, &response); err != nil {
		return err
	}
	tmpl := &voiceSessionTemplate{
		Title:    response.Data.Title,
		Agent:    response.Data.Agent,
		Model:    response.Data.Model,
		Location: response.Data.Location,
	}
	tmpl.Title = "Assistant"
	if tmpl.Location == nil || !filepath.IsAbs(tmpl.Location.Directory) {
		if v.envTemplate != nil && v.envTemplate.Location != nil {
			l := *v.envTemplate.Location
			tmpl.Location = &l
		}
	}
	return v.updateTemplate(session, tmpl)
}

func (v *voiceRelay) initializeSession(ctx context.Context) error {
	session := v.activeSession()
	err := v.fetchSessionTemplate(ctx, session)
	if err == nil {
		return nil
	}
	if isSessionNotFound(err) {
		_, repErr := v.replaceSession(ctx, session)
		return repErr
	}
	return err
}

func newVoiceSessionID() (string, error) {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	var data [26]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	id := make([]byte, 0, 4+len(data))
	id = append(id, "ses_"...)
	for _, b := range data {
		id = append(id, alphabet[int(b)%len(alphabet)])
	}
	return string(id), nil
}

func (v *voiceRelay) replaceSession(ctx context.Context, deleted string) (string, error) {
	v.sessionMu.Lock()
	if v.session != "" && v.session != deleted {
		active := v.session
		v.sessionMu.Unlock()
		return active, nil
	}
	tmpl := v.mergedTemplateLocked()
	if tmpl == nil {
		v.sessionMu.Unlock()
		return "", errors.New("Assistant session template unavailable")
	}
	candidate := v.sessionState.PendingSession
	if candidate == "" || candidate == deleted || !voiceSessionID.MatchString(candidate) {
		var err error
		candidate, err = newVoiceSessionID()
		if err != nil {
			v.sessionMu.Unlock()
			return "", err
		}
		v.sessionState.PendingSession = candidate
		if err := v.saveSessionStateLocked(); err != nil {
			v.sessionMu.Unlock()
			return "", err
		}
	}
	v.sessionMu.Unlock()

	body, err := json.Marshal(voiceSessionCreateRequest{
		ID:       candidate,
		Title:    tmpl.Title,
		Agent:    tmpl.Agent,
		Model:    tmpl.Model,
		Location: tmpl.Location,
	})
	if err != nil {
		return "", err
	}
	var response voiceSessionResponse
	if err := v.request(ctx, http.MethodPost, v.server+"/api/session", v.serverAuth, body, &response); err != nil {
		return "", err
	}
	newID := response.Data.ID
	if !voiceSessionID.MatchString(newID) {
		newID = candidate
	}
	v.sessionMu.Lock()
	defer v.sessionMu.Unlock()
	if v.sessionState.PendingSession == candidate {
		v.sessionState.PendingSession = ""
		if v.session == deleted || v.session == "" {
			v.sessionState.ActiveSession = newID
			v.session = newID
		}
		if err := v.saveSessionStateLocked(); err != nil {
			return "", err
		}
	}
	return newID, nil
}
