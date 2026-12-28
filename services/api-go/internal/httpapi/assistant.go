package httpapi

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/assistant"
)

type assistantConversationRequest struct {
	Title string `json:"title"`
}

type assistantMessageRequest struct {
	ConversationID string `json:"conversation_id"`
	Content        string `json:"content"`
}

type assistantFeedbackRequest struct {
	Rating string `json:"rating"`
	Reason string `json:"reason"`
}

type assistantMemoryRequest struct {
	Content string `json:"content"`
}

func (s *Server) requireAssistant(w http.ResponseWriter) bool {
	if s.assistant == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "assistant unavailable: DATABASE_URL not configured"})
		return false
	}
	return true
}

func (s *Server) requireAssistantWriter(w http.ResponseWriter, r *http.Request) (accounts.AuthContext, string, bool) {
	if !s.requireAssistant(w) {
		return accounts.AuthContext{}, "", false
	}
	ac, token, ok := s.requireAccount(w, r)
	if !ok {
		return accounts.AuthContext{}, "", false
	}
	if !accounts.CanWrite(ac.Role) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "viewer role is read-only"})
		return accounts.AuthContext{}, "", false
	}
	return ac, token, true
}

func (s *Server) writeAssistantError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, assistant.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	case errors.Is(err, assistant.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	case errors.Is(err, assistant.ErrUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
	case errors.Is(err, assistant.ErrNoSpeech):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error()})
	case errors.Is(err, assistant.ErrUpstream):
		if s.log != nil {
			s.log.Error("assistant_upstream_failed", "err", err)
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "assistant upstream request failed"})
	default:
		if s.log != nil {
			s.log.Error("assistant_operation_failed", "err", err)
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "assistant operation failed"})
	}
}

func (s *Server) handleAssistantConversationCreate(w http.ResponseWriter, r *http.Request) {
	ac, _, ok := s.requireAssistantWriter(w, r)
	if !ok {
		return
	}
	var req assistantConversationRequest
	if err := decodeReviewJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	conv, err := s.assistant.CreateConversation(r.Context(), ac.Tenant.ID, ac.User.ID, req.Title)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "assistant_conversation_created", "tenant_id="+ac.Tenant.ID+" conversation_id="+conv.ID) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"conversation": conv})
}

func (s *Server) handleAssistantConversationList(w http.ResponseWriter, r *http.Request) {
	if !s.requireAssistant(w) {
		return
	}
	ac, _, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	convs, err := s.assistant.ListConversations(r.Context(), ac.Tenant.ID, ac.User.ID)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversations": convs, "count": len(convs)})
}

func (s *Server) handleAssistantConversationGet(w http.ResponseWriter, r *http.Request) {
	if !s.requireAssistant(w) {
		return
	}
	ac, _, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	detail, err := s.assistant.GetConversation(r.Context(), ac.Tenant.ID, ac.User.ID, strings.TrimSpace(r.PathValue("id")))
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleAssistantConversationDelete(w http.ResponseWriter, r *http.Request) {
	ac, _, ok := s.requireAssistantWriter(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.assistant.DeleteConversation(r.Context(), ac.Tenant.ID, ac.User.ID, id); err != nil {
		s.writeAssistantError(w, err)
		return
	}
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "assistant_conversation_deleted", "tenant_id="+ac.Tenant.ID+" conversation_id="+id) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleAssistantMessageSend(w http.ResponseWriter, r *http.Request) {
	ac, _, ok := s.requireAssistantWriter(w, r)
	if !ok {
		return
	}
	// The chat call may outlast the server-wide WriteTimeout; extend it so the
	// reply is delivered instead of silently dropped.
	extendDeadlines(w, 0, s.assistantMessageWriteWindow())
	var req assistantMessageRequest
	if err := decodeReviewJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	convID := strings.TrimSpace(r.PathValue("id"))
	if convID == "" {
		convID = strings.TrimSpace(req.ConversationID)
	}
	res, err := s.assistant.SendMessage(r.Context(), ac.Tenant.ID, ac.User.ID, convID, req.Content)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "assistant_message_sent", "tenant_id="+ac.Tenant.ID+" conversation_id="+res.Conversation.ID+" source="+res.Source) {
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleAssistantFeedbackSubmit(w http.ResponseWriter, r *http.Request) {
	ac, _, ok := s.requireAssistantWriter(w, r)
	if !ok {
		return
	}
	var req assistantFeedbackRequest
	if err := decodeReviewJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	messageID := strings.TrimSpace(r.PathValue("id"))
	fb, err := s.assistant.SubmitFeedback(r.Context(), ac.Tenant.ID, ac.User.ID, messageID, req.Rating, req.Reason)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "assistant_feedback_recorded", "tenant_id="+ac.Tenant.ID+" message_id="+fb.MessageID+" rating="+fb.Rating) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"feedback": fb})
}

func (s *Server) handleAssistantMemoryList(w http.ResponseWriter, r *http.Request) {
	if !s.requireAssistant(w) {
		return
	}
	ac, _, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	items, err := s.assistant.ListMemory(r.Context(), ac.Tenant.ID, ac.User.ID)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items), "limit": assistant.MaxMemoryItems})
}

func (s *Server) handleAssistantMemoryCreate(w http.ResponseWriter, r *http.Request) {
	ac, _, ok := s.requireAssistantWriter(w, r)
	if !ok {
		return
	}
	var req assistantMemoryRequest
	if err := decodeReviewJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	item, err := s.assistant.CreateMemory(r.Context(), ac.Tenant.ID, ac.User.ID, req.Content)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "assistant_memory_added", "tenant_id="+ac.Tenant.ID+" memory_id="+item.ID) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"item": item})
}

func (s *Server) handleAssistantMemoryUpdate(w http.ResponseWriter, r *http.Request) {
	ac, _, ok := s.requireAssistantWriter(w, r)
	if !ok {
		return
	}
	var req assistantMemoryRequest
	if err := decodeReviewJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	item, err := s.assistant.UpdateMemory(r.Context(), ac.Tenant.ID, ac.User.ID, id, req.Content)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "assistant_memory_updated", "tenant_id="+ac.Tenant.ID+" memory_id="+item.ID) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": item})
}

func (s *Server) handleAssistantMemoryDelete(w http.ResponseWriter, r *http.Request) {
	ac, _, ok := s.requireAssistantWriter(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.assistant.DeleteMemory(r.Context(), ac.Tenant.ID, ac.User.ID, id); err != nil {
		s.writeAssistantError(w, err)
		return
	}
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "assistant_memory_deleted", "tenant_id="+ac.Tenant.ID+" memory_id="+id) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

var allowedAudioExt = map[string]bool{
	".webm": true, ".ogg": true, ".oga": true, ".wav": true, ".mp3": true,
	".m4a": true, ".mp4": true, ".flac": true, ".opus": true, ".aac": true, ".amr": true,
}

var audioExtByContentType = map[string]struct {
	ext  string
	mime string
}{
	"audio/webm":  {".webm", "audio/webm"},
	"video/webm":  {".webm", "audio/webm"},
	"audio/ogg":   {".ogg", "audio/ogg"},
	"audio/wav":   {".wav", "audio/wav"},
	"audio/x-wav": {".wav", "audio/wav"},
	"audio/wave":  {".wav", "audio/wav"},
	"audio/mpeg":  {".mp3", "audio/mpeg"},
	"audio/mp3":   {".mp3", "audio/mpeg"},
	"audio/mp4":   {".m4a", "audio/mp4"},
	"audio/m4a":   {".m4a", "audio/mp4"},
	"video/mp4":   {".m4a", "audio/mp4"},
	"audio/flac":  {".flac", "audio/flac"},
	"audio/opus":  {".opus", "audio/ogg"},
	"audio/aac":   {".aac", "audio/aac"},
	"audio/amr":   {".amr", "audio/amr"},
}

var mimeByExt = map[string]string{
	".webm": "audio/webm", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".wav": "audio/wav",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".mp4": "audio/mp4", ".flac": "audio/flac",
	".opus": "audio/ogg", ".aac": "audio/aac", ".amr": "audio/amr",
}

// resolveAudioFormat validates an uploaded filename/content type and returns a
// safe server-side filename plus a clean content type for the STT service.
func resolveAudioFormat(filename, contentType string) (string, string, bool) {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	baseType := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if allowedAudioExt[ext] {
		mime := mimeByExt[ext]
		if _, ok := audioExtByContentType[baseType]; ok {
			mime = baseType
		}
		return "upload" + ext, mime, true
	}
	if info, ok := audioExtByContentType[baseType]; ok {
		return "upload" + info.ext, info.mime, true
	}
	return "", "", false
}

func (s *Server) handleAssistantTranscribe(w http.ResponseWriter, r *http.Request) {
	if !s.requireAssistant(w) {
		return
	}
	ac, _, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	if !accounts.CanWrite(ac.Role) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "viewer role is read-only"})
		return
	}
	if s.stt == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "speech-to-text unavailable: STT_URL not configured"})
		return
	}
	// Uploading up to MaxAudioBytes and the STT call can both outlast the
	// server-wide Read/WriteTimeout; extend them only for authorised writers.
	readWindow, writeWindow := s.transcribeWindows()
	extendDeadlines(w, readWindow, writeWindow)
	r.Body = http.MaxBytesReader(w, r.Body, assistant.MaxAudioBytes+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "audio file is too large (max 10 MB)"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid multipart form"})
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("audio")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "audio file field is required"})
		return
	}
	defer file.Close()
	safeName, cleanType, okFormat := resolveAudioFormat(header.Filename, header.Header.Get("Content-Type"))
	if !okFormat {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": "unsupported audio type"})
		return
	}
	audio, err := io.ReadAll(io.LimitReader(file, assistant.MaxAudioBytes+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "failed to read audio upload"})
		return
	}
	if len(audio) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "audio file is empty"})
		return
	}
	if len(audio) > assistant.MaxAudioBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "audio file is too large (max 10 MB)"})
		return
	}
	tr, err := s.assistant.Transcribe(r.Context(), safeName, cleanType, audio)
	if err != nil {
		s.writeAssistantError(w, err)
		return
	}
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "assistant_transcribed", "tenant_id="+ac.Tenant.ID+" chars="+strconv.Itoa(len(tr.Text))) {
		return
	}
	writeJSON(w, http.StatusOK, tr)
}
