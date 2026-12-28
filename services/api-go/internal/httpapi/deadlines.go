package httpapi

import (
	"net/http"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/assistant"
)

// The API's http.Server applies short server-wide ReadTimeout/WriteTimeout
// values (see cmd/api). The assistant endpoints wait on an LLM or a
// speech-to-text service whose own timeouts (LLM_TIMEOUT, STT_TIMEOUT) are far
// longer. Without a per-request extension, a reply that takes longer than the
// server's WriteTimeout is computed and persisted but never delivered: the
// write fails silently and the client sees the connection drop.

const (
	// deadlineSlack covers request decoding, persistence, audit and response
	// encoding around the upstream call.
	deadlineSlack = 10 * time.Second
	// audioUploadWindow bounds how long a client may take to upload one audio
	// file (at most assistant.MaxAudioBytes) to the transcribe endpoint.
	audioUploadWindow = 60 * time.Second
)

// extendDeadlines replaces the connection's read and write deadlines for the
// current request, measured from now. A non-positive duration leaves that
// deadline unchanged. Writers that cannot control deadlines (for example
// httptest.ResponseRecorder) are ignored; middleware wrappers must implement
// Unwrap so the real connection stays reachable.
func extendDeadlines(w http.ResponseWriter, read, write time.Duration) {
	rc := http.NewResponseController(w)
	now := time.Now()
	if read > 0 {
		_ = rc.SetReadDeadline(now.Add(read))
	}
	if write > 0 {
		_ = rc.SetWriteDeadline(now.Add(write))
	}
}

// assistantMessageWriteWindow is the write deadline for sending one assistant
// message: one chat call plus slack.
func (s *Server) assistantMessageWriteWindow() time.Duration {
	return assistant.EffectiveChatTimeout(s.cfg.LLMTimeout) + deadlineSlack
}

// transcribeWindows returns the read and write deadlines for one
// transcription: the upload window for reading, and upload plus one STT call
// plus slack for writing.
func (s *Server) transcribeWindows() (read, write time.Duration) {
	read = audioUploadWindow
	write = audioUploadWindow + assistant.EffectiveSTTTimeout(s.cfg.STTTimeout) + deadlineSlack
	return read, write
}
