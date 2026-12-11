package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	scmcp "github.com/frankxiong/sc-search/internal/mcp"
	"github.com/frankxiong/sc-search/internal/orchestrate"
)

var errBodyTooLarge = errors.New("request body exceeds 64KB")

// AskResponse is the documented POST /v1/ask envelope.
type AskResponse struct {
	OK             bool   `json:"ok"`
	Status         string `json:"status"`
	Primary        string `json:"primary"`
	VerificationOK bool   `json:"verification_ok"`
	Stale          bool   `json:"stale"`
	GameVersion    string `json:"game_version"`
	Markdown       string `json:"markdown"`
	SessionID      string `json:"session_id,omitempty"`
	Result         any    `json:"result,omitempty"`
	ElapsedMS      int64  `json:"elapsed_ms"`
}

func (s *Server) handleAsk(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > maxRequestBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, errBodyTooLarge.Error())
		return
	}
	started := time.Now()
	req, err := decodeAskRequest(w, r)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errBodyTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		writeError(w, status, err.Error())
		return
	}
	focus, ok := s.sessions.Get(req.SessionID)
	var pointer *SessionFocus
	if ok {
		pointer = &focus
	}
	result := orchestrate.NewEngine(s.db).Ask(r.Context(), buildAskInput(req, pointer))
	md := strings.TrimSpace(result.AnswerDraft)
	if req.Format == "markdown" {
		if rendered, _ := scmcp.RenderAskMarkdown(result); rendered != "" {
			md = rendered
		}
	}
	response := AskResponse{
		OK:             result.OK,
		Status:         result.Status,
		Primary:        result.Primary,
		VerificationOK: verificationOK(result),
		Stale:          staleResult(result),
		GameVersion:    gameVersion(result),
		Markdown:       md,
		SessionID:      req.SessionID,
		ElapsedMS:      time.Since(started).Milliseconds(),
	}
	if response.GameVersion == "" {
		response.GameVersion = s.liveVersion(r.Context())
	}
	if req.Format == "json" {
		response.Result = result
	}
	if req.SessionID != "" {
		s.sessions.Put(req.SessionID, SessionFocus{
			Entities: focusEntities(result, req.Entities),
			Intent:   req.Intent,
			Slots:    cloneConstraints(req.Constraints),
			Question: req.Question,
		})
	}
	writeJSON(w, http.StatusOK, response)
}

func decodeAskRequest(w http.ResponseWriter, r *http.Request) (AskRequest, error) {
	if r.Body == nil {
		return AskRequest{}, fmt.Errorf("request body is required")
	}
	body := http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	decoder := json.NewDecoder(body)
	var req AskRequest
	if err := decoder.Decode(&req); err != nil {
		if isMaxBytes(err) {
			return AskRequest{}, errBodyTooLarge
		}
		if errors.Is(err, io.EOF) {
			return AskRequest{}, fmt.Errorf("request body is required")
		}
		return AskRequest{}, fmt.Errorf("invalid JSON: %v", err)
	}
	if err := ensureEOF(decoder); err != nil {
		return AskRequest{}, err
	}
	if err := req.normalize(); err != nil {
		return AskRequest{}, err
	}
	return req, nil
}

func ensureEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return fmt.Errorf("request body must contain exactly one JSON object")
		}
		return fmt.Errorf("invalid trailing data: %v", err)
	}
	return nil
}

func isMaxBytes(err error) bool {
	var maxErr *http.MaxBytesError
	return errors.As(err, &maxErr)
}

func (s *Server) liveVersion(ctx context.Context) string {
	version, err := queryLiveVersion(ctx, s.db)
	if err != nil {
		return ""
	}
	return version
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "db unavailable")
		return
	}
	var one int
	if err := s.db.QueryRowContext(r.Context(), `SELECT 1`).Scan(&one); err != nil || one != 1 {
		writeError(w, http.StatusServiceUnavailable, "db probe failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": message})
}

func cloneConstraints(in map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range in {
		out[key] = value
	}
	return out
}
