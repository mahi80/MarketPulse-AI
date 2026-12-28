package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/assistant"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
)

// shortTimeoutServer serves h through a real http.Server whose server-wide
// timeouts are much shorter than the work a slow endpoint does, mirroring the
// production setup in cmd/api.
func shortTimeoutServer(t *testing.T, h http.Handler, timeout time.Duration) *httptest.Server {
	t.Helper()
	ts := httptest.NewUnstartedServer(h)
	ts.Config.ReadTimeout = timeout
	ts.Config.WriteTimeout = timeout
	ts.Start()
	t.Cleanup(ts.Close)
	return ts
}

func slowAssistantServer(t *testing.T) (*Server, *fakeAssistantService) {
	t.Helper()
	s, _, _ := accountServer(t, config.Config{})
	owner := testAccountContext("owner")
	s.accounts = &fakeAccountStore{
		sessionFn: func(ctx context.Context, token string) (accounts.AuthContext, error) {
			if token == "owner-token" {
				return owner, nil
			}
			return accounts.AuthContext{}, accounts.ErrUnauthenticated
		},
	}
	svc := &fakeAssistantService{}
	s.assistant = svc
	s.stt = fakeSTT{}
	return s, svc
}

func doLive(t *testing.T, req *http.Request) (int, string) {
	t.Helper()
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "owner-token"})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed (response dropped by server timeout?): %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body (response cut off by server timeout?): %v", err)
	}
	return resp.StatusCode, string(body)
}

// TestAssistantMessageOutlastsServerWriteTimeout guards against replies being
// computed and then dropped because the chat call outlasted WriteTimeout.
func TestAssistantMessageOutlastsServerWriteTimeout(t *testing.T) {
	const serverTimeout = 200 * time.Millisecond
	s, svc := slowAssistantServer(t)
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	conv := assistant.Conversation{ID: "conv-20261228T100000Z-11111111", Title: "Research", CreatedAt: now, UpdatedAt: now}
	svc.sendFn = func(ctx context.Context, tenantID, userID, conversationID, content string) (assistant.SendResult, error) {
		time.Sleep(3 * serverTimeout) // a slow model reply
		return assistant.SendResult{
			Conversation:     conv,
			AssistantMessage: assistant.Message{ID: "msg-20261228T100000Z-33333333", ConversationID: conv.ID, Role: "assistant", Content: "slow but delivered", CreatedAt: now},
			Source:           "model",
		}, nil
	}
	ts := shortTimeoutServer(t, s.Handler(), serverTimeout)

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/assistant/messages", strings.NewReader(`{"content":"Explain VIX"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	code, body := doLive(t, req)
	if code != http.StatusCreated || !strings.Contains(body, "slow but delivered") {
		t.Fatalf("status = %d body=%s", code, body)
	}
}

// TestAssistantTranscribeOutlastsServerWriteTimeout does the same for the
// speech-to-text endpoint.
func TestAssistantTranscribeOutlastsServerWriteTimeout(t *testing.T) {
	const serverTimeout = 200 * time.Millisecond
	s, svc := slowAssistantServer(t)
	svc.transcribeFn = func(ctx context.Context, filename, contentType string, audio []byte) (assistant.Transcript, error) {
		time.Sleep(3 * serverTimeout) // a slow transcription
		return assistant.Transcript{Text: "slow transcript delivered"}, nil
	}
	ts := shortTimeoutServer(t, s.Handler(), serverTimeout)

	body, contentType := multipartAudio(t, "audio", "note.webm", "audio/webm", []byte("fake-audio-bytes"))
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/assistant/transcribe", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	code, respBody := doLive(t, req)
	if code != http.StatusOK || !strings.Contains(respBody, "slow transcript delivered") {
		t.Fatalf("status = %d body=%s", code, respBody)
	}
}

func TestAssistantDeadlineWindowsFollowConfig(t *testing.T) {
	s, _, _ := accountServer(t, config.Config{LLMTimeout: 90 * time.Second, STTTimeout: 30 * time.Second})
	if got, want := s.assistantMessageWriteWindow(), 90*time.Second+deadlineSlack; got != want {
		t.Fatalf("message write window = %s, want %s", got, want)
	}
	read, write := s.transcribeWindows()
	if read != audioUploadWindow || write != audioUploadWindow+30*time.Second+deadlineSlack {
		t.Fatalf("transcribe windows = %s/%s", read, write)
	}

	// Unset timeouts follow the clients' own defaults.
	s, _, _ = accountServer(t, config.Config{})
	if got, want := s.assistantMessageWriteWindow(), assistant.DefaultChatTimeout+deadlineSlack; got != want {
		t.Fatalf("default message write window = %s, want %s", got, want)
	}
	if _, write := s.transcribeWindows(); write != audioUploadWindow+assistant.DefaultSTTTimeout+deadlineSlack {
		t.Fatalf("default transcribe write window = %s", write)
	}
}
