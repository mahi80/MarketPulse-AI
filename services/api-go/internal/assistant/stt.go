package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path/filepath"
	"strings"
	"time"
)

// STTClient adapts an HTTP speech-to-text service (faster-whisper FastAPI)
// exposing GET /health and POST /transcribe with a multipart "audio" field.
type STTClient struct {
	baseURL string
	http    *http.Client
}

// DefaultSTTTimeout bounds one transcription call when no timeout is configured.
const DefaultSTTTimeout = 120 * time.Second

// EffectiveSTTTimeout returns the transcription timeout the client applies for
// a configured value: non-positive values fall back to DefaultSTTTimeout.
func EffectiveSTTTimeout(configured time.Duration) time.Duration {
	if configured <= 0 {
		return DefaultSTTTimeout
	}
	return configured
}

// NewSTTClient builds an STT adapter with a bounded request timeout.
func NewSTTClient(baseURL string, timeout time.Duration) *STTClient {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	return &STTClient{baseURL: base, http: &http.Client{Timeout: EffectiveSTTTimeout(timeout)}}
}

func safeAudioFilename(filename, contentType string) string {
	base := filepath.Base(strings.TrimSpace(filename))
	base = strings.ReplaceAll(base, "\\", "_")
	base = strings.ReplaceAll(base, "\"", "_")
	base = strings.ReplaceAll(base, "\n", "_")
	base = strings.ReplaceAll(base, "\r", "_")
	if base == "" || base == "." || base == "/" {
		switch {
		case strings.Contains(contentType, "ogg"):
			return "audio.ogg"
		case strings.Contains(contentType, "wav"):
			return "audio.wav"
		case strings.Contains(contentType, "mp4"), strings.Contains(contentType, "m4a"):
			return "audio.m4a"
		case strings.Contains(contentType, "mpeg"), strings.Contains(contentType, "mp3"):
			return "audio.mp3"
		default:
			return "audio.webm"
		}
	}
	return base
}

// Transcribe uploads audio bytes to the STT service and decodes the transcript.
func (c *STTClient) Transcribe(ctx context.Context, filename, contentType string, audio []byte) (Transcript, error) {
	if c == nil || c.baseURL == "" {
		return Transcript{}, fmt.Errorf("STT base URL is not configured")
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="audio"; filename="%s"`, safeAudioFilename(filename, contentType)))
	h.Set("Content-Type", contentType)
	part, err := mw.CreatePart(h)
	if err != nil {
		return Transcript{}, fmt.Errorf("build audio part: %w", err)
	}
	if _, err := part.Write(audio); err != nil {
		return Transcript{}, fmt.Errorf("write audio part: %w", err)
	}
	if err := mw.Close(); err != nil {
		return Transcript{}, fmt.Errorf("close multipart: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/transcribe", &buf)
	if err != nil {
		return Transcript{}, fmt.Errorf("build STT request: %w", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		return Transcript{}, fmt.Errorf("STT request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return Transcript{}, fmt.Errorf("read STT response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return Transcript{}, fmt.Errorf("STT service returned status %d", resp.StatusCode)
	}
	var tr Transcript
	if err := json.Unmarshal(body, &tr); err != nil {
		return Transcript{}, fmt.Errorf("decode STT response: %w", err)
	}
	return tr, nil
}

// Health probes the STT service /health endpoint.
func (c *STTClient) Health(ctx context.Context) error {
	if c == nil || c.baseURL == "" {
		return fmt.Errorf("STT base URL is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/health", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("STT health status %d", resp.StatusCode)
	}
	return nil
}
