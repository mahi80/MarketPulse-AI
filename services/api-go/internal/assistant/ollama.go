package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// OllamaClient adapts a local Ollama server's /api/chat endpoint.
type OllamaClient struct {
	baseURL string
	model   string
	http    *http.Client
}

// DefaultChatTimeout bounds one Ollama chat call when no timeout is configured.
const DefaultChatTimeout = 60 * time.Second

// EffectiveChatTimeout returns the chat-call timeout the client applies for a
// configured value: non-positive values fall back to DefaultChatTimeout.
func EffectiveChatTimeout(configured time.Duration) time.Duration {
	if configured <= 0 {
		return DefaultChatTimeout
	}
	return configured
}

// NewOllamaClient builds an Ollama adapter. Empty model defaults to qwen2.5:7b.
func NewOllamaClient(baseURL, model string, timeout time.Duration) *OllamaClient {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	m := strings.TrimSpace(model)
	if m == "" {
		m = "qwen2.5:7b"
	}
	return &OllamaClient{baseURL: base, model: m, http: &http.Client{Timeout: EffectiveChatTimeout(timeout)}}
}

// Model returns the configured model name.
func (c *OllamaClient) Model() string { return c.model }

type ollamaChatRequest struct {
	Model    string        `json:"model"`
	Messages []ChatMessage `json:"messages"`
	Stream   bool          `json:"stream"`
	Options  struct {
		Temperature float64 `json:"temperature"`
	} `json:"options"`
}

type ollamaChatResponse struct {
	Message ChatMessage `json:"message"`
	Error   string      `json:"error"`
}

// Chat sends the prompt to Ollama and returns the assistant message.
func (c *OllamaClient) Chat(ctx context.Context, messages []ChatMessage) (ChatReply, error) {
	if c == nil || c.baseURL == "" {
		return ChatReply{}, fmt.Errorf("ollama base URL is not configured")
	}
	reqBody := ollamaChatRequest{Model: c.model, Messages: messages, Stream: false}
	reqBody.Options.Temperature = 0.3
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return ChatReply{}, fmt.Errorf("encode ollama request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/chat", bytes.NewReader(raw))
	if err != nil {
		return ChatReply{}, fmt.Errorf("build ollama request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return ChatReply{}, fmt.Errorf("ollama request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return ChatReply{}, fmt.Errorf("read ollama response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return ChatReply{}, fmt.Errorf("ollama returned status %d", resp.StatusCode)
	}
	var parsed ollamaChatResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ChatReply{}, fmt.Errorf("decode ollama response: %w", err)
	}
	if parsed.Error != "" {
		return ChatReply{}, fmt.Errorf("ollama error: %s", truncateRunes(parsed.Error, 200))
	}
	content := strings.TrimSpace(parsed.Message.Content)
	if content == "" {
		return ChatReply{}, fmt.Errorf("ollama returned an empty reply")
	}
	return ChatReply{Content: content, Model: c.model}, nil
}

// Health probes Ollama's /api/tags endpoint.
func (c *OllamaClient) Health(ctx context.Context) error {
	if c == nil || c.baseURL == "" {
		return fmt.Errorf("ollama base URL is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/tags", nil)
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
		return fmt.Errorf("ollama health status %d", resp.StatusCode)
	}
	return nil
}
