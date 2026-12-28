package assistant

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

type memStore struct {
	convs map[string]*Conversation
	scope map[string][2]string // convID -> tenantID,userID
	msgs  map[string][]Message
	seq   int
	now   time.Time
}

func newMemStore() *memStore {
	return &memStore{
		convs: map[string]*Conversation{},
		scope: map[string][2]string{},
		msgs:  map[string][]Message{},
		now:   time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
}

func (m *memStore) nextID(prefix string) string {
	m.seq++
	return fmt.Sprintf("%s-20260102T030405Z-%08x", prefix, m.seq)
}

func (m *memStore) CreateConversation(_ context.Context, tenantID, userID, title string) (Conversation, error) {
	id := m.nextID("conv")
	c := Conversation{ID: id, Title: cleanTitle(title), CreatedAt: m.now, UpdatedAt: m.now}
	m.convs[id] = &c
	m.scope[id] = [2]string{tenantID, userID}
	m.msgs[id] = []Message{}
	return c, nil
}

func (m *memStore) ListConversations(_ context.Context, tenantID, userID string) ([]Conversation, error) {
	out := []Conversation{}
	for id, c := range m.convs {
		if m.scope[id] == [2]string{tenantID, userID} {
			c.MessageCount = len(m.msgs[id])
			out = append(out, *c)
		}
	}
	return out, nil
}

func (m *memStore) GetConversation(_ context.Context, tenantID, userID, id string) (ConversationDetail, error) {
	c, ok := m.convs[id]
	if !ok || m.scope[id] != [2]string{tenantID, userID} {
		return ConversationDetail{}, newErr(ErrNotFound, "conversation not found")
	}
	cp := *c
	cp.MessageCount = len(m.msgs[id])
	return ConversationDetail{Conversation: cp, Messages: append([]Message{}, m.msgs[id]...)}, nil
}

func (m *memStore) DeleteConversation(_ context.Context, tenantID, userID, id string) error {
	if _, ok := m.convs[id]; !ok || m.scope[id] != [2]string{tenantID, userID} {
		return newErr(ErrNotFound, "conversation not found")
	}
	delete(m.convs, id)
	delete(m.scope, id)
	delete(m.msgs, id)
	return nil
}

func (m *memStore) AddMessage(_ context.Context, tenantID, userID, convID, role, content, model string) (Message, error) {
	c, ok := m.convs[convID]
	if !ok || m.scope[convID] != [2]string{tenantID, userID} {
		return Message{}, newErr(ErrNotFound, "conversation not found")
	}
	if role == "user" && c.Title == DefaultTitle {
		c.Title = cleanTitle(deriveTitle(content))
	}
	m.seq++
	msg := Message{
		ID: m.nextID("msg"), ConversationID: convID, Role: role,
		Content: content, Model: model, CreatedAt: m.now.Add(time.Duration(m.seq) * time.Second),
	}
	m.msgs[convID] = append(m.msgs[convID], msg)
	c.UpdatedAt = msg.CreatedAt
	return msg, nil
}

func (m *memStore) RecentMessages(_ context.Context, tenantID, userID, convID string, limit int) ([]ChatMessage, error) {
	if _, ok := m.convs[convID]; !ok || m.scope[convID] != [2]string{tenantID, userID} {
		return nil, newErr(ErrNotFound, "conversation not found")
	}
	msgs := m.msgs[convID]
	if limit > 0 && len(msgs) > limit {
		msgs = msgs[len(msgs)-limit:]
	}
	out := make([]ChatMessage, 0, len(msgs))
	for _, msg := range msgs {
		out = append(out, ChatMessage{Role: msg.Role, Content: msg.Content})
	}
	return out, nil
}

type fakeChat struct {
	reply ChatReply
	err   error
	got   []ChatMessage
	calls int
}

func (f *fakeChat) Chat(_ context.Context, messages []ChatMessage) (ChatReply, error) {
	f.calls++
	f.got = append([]ChatMessage{}, messages...)
	if f.err != nil {
		return ChatReply{}, f.err
	}
	return f.reply, nil
}

func (f *fakeChat) Health(context.Context) error { return nil }

type fakeSTT struct {
	tr       Transcript
	err      error
	filename string
	mime     string
	audio    []byte
	calls    int
}

func (f *fakeSTT) Transcribe(_ context.Context, filename, contentType string, audio []byte) (Transcript, error) {
	f.calls++
	f.filename = filename
	f.mime = contentType
	f.audio = append([]byte{}, audio...)
	if f.err != nil {
		return Transcript{}, f.err
	}
	return f.tr, nil
}

func (f *fakeSTT) Health(context.Context) error { return nil }

const (
	testTenant = "ten-20260101T000000Z-aaaaaaaa"
	testUserA  = "usr-20260101T000000Z-00000001"
	testUserB  = "usr-20260101T000000Z-00000002"
)

func TestServiceSendMessageModelReplyAndPrompt(t *testing.T) {
	store := newMemStore()
	chat := &fakeChat{reply: ChatReply{Content: "What changed\nFact-based reply.", Model: "qwen-test"}}
	svc := NewService(store, chat, nil)
	res, err := svc.SendMessage(context.Background(), testTenant, testUserA, "", "Explain the NIFTY basis setup")
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if res.Source != "model" {
		t.Fatalf("source = %q, want model", res.Source)
	}
	if res.AssistantMessage.Model != "qwen-test" {
		t.Fatalf("assistant model = %q", res.AssistantMessage.Model)
	}
	if !strings.Contains(res.AssistantMessage.Content, Disclaimer) {
		t.Fatalf("assistant reply missing disclaimer: %q", res.AssistantMessage.Content)
	}
	if !strings.HasPrefix(res.AssistantMessage.Content, "What changed") {
		t.Fatalf("model reply content not preserved: %q", res.AssistantMessage.Content)
	}
	if res.Conversation.Title != "Explain the NIFTY basis setup" {
		t.Fatalf("conversation title = %q", res.Conversation.Title)
	}
	if res.Conversation.MessageCount != 2 {
		t.Fatalf("message_count = %d, want 2", res.Conversation.MessageCount)
	}
	if chat.calls != 1 || len(chat.got) < 2 {
		t.Fatalf("chat calls=%d messages=%d", chat.calls, len(chat.got))
	}
	if chat.got[0].Role != "system" || !strings.Contains(chat.got[0].Content, "What changed") ||
		!strings.Contains(chat.got[0].Content, "Do not provide personalized investment advice") {
		t.Fatalf("system prompt missing safety contract: %q", chat.got[0].Content)
	}
	if chat.got[1].Role != "user" || chat.got[1].Content != "Explain the NIFTY basis setup" {
		t.Fatalf("user prompt turn = %+v", chat.got[1])
	}
}

func TestServiceSendMessageDoesNotDuplicateDisclaimer(t *testing.T) {
	store := newMemStore()
	reply := "What changed\nSome text. This is not personalized investment advice."
	chat := &fakeChat{reply: ChatReply{Content: reply, Model: "m"}}
	svc := NewService(store, chat, nil)
	res, err := svc.SendMessage(context.Background(), testTenant, testUserA, "", "hello")
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if n := strings.Count(res.AssistantMessage.Content, "not personalized investment advice"); n != 1 {
		t.Fatalf("disclaimer mentions = %d, want 1 content=%q", n, res.AssistantMessage.Content)
	}
}

func TestServiceSendMessageFallbackOnModelFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		chat ChatClient
	}{
		{"chat error", &fakeChat{err: errors.New("upstream secret detail")}},
		{"nil chat", nil},
		{"empty reply", &fakeChat{reply: ChatReply{Content: "   "}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newMemStore()
			svc := NewService(store, tc.chat, nil)
			res, err := svc.SendMessage(context.Background(), testTenant, testUserA, "", "What is the risk in my plan?")
			if err != nil {
				t.Fatalf("SendMessage: %v", err)
			}
			if res.Source != "fallback" || res.AssistantMessage.Model != "fallback" {
				t.Fatalf("source=%q model=%q", res.Source, res.AssistantMessage.Model)
			}
			content := res.AssistantMessage.Content
			for _, heading := range []string{"What changed", "Why might it matter", "Evidence", "Uncertainty", "Relevance to user", "What to investigate next"} {
				if !strings.Contains(content, heading) {
					t.Fatalf("fallback missing heading %q: %s", heading, content)
				}
			}
			if !strings.Contains(content, "not personalized investment advice") {
				t.Fatalf("fallback missing disclaimer: %s", content)
			}
			if strings.Contains(content, "upstream secret detail") {
				t.Fatalf("fallback leaked upstream error: %s", content)
			}
		})
	}
}

func TestServiceConversationScopeHistoryAndDelete(t *testing.T) {
	store := newMemStore()
	chat := &fakeChat{reply: ChatReply{Content: "reply one", Model: "m"}}
	svc := NewService(store, chat, nil)
	ctx := context.Background()
	first, err := svc.SendMessage(ctx, testTenant, testUserA, "", "first question")
	if err != nil {
		t.Fatalf("first SendMessage: %v", err)
	}
	convID := first.Conversation.ID
	second, err := svc.SendMessage(ctx, testTenant, testUserA, convID, "follow up")
	if err != nil {
		t.Fatalf("second SendMessage: %v", err)
	}
	if second.Conversation.MessageCount != 4 {
		t.Fatalf("message_count = %d, want 4", second.Conversation.MessageCount)
	}
	// The model prompt must contain the prior assistant reply and the follow-up.
	joined := ""
	for _, m := range chat.got {
		joined += m.Role + ":" + m.Content + "\n"
	}
	if !strings.Contains(joined, "assistant:") || !strings.Contains(joined, "reply one") || !strings.Contains(joined, "follow up") {
		t.Fatalf("prompt missing conversation history: %s", joined)
	}

	// Another user in the same tenant, and the same user in another tenant,
	// cannot read, list, send into or delete the conversation.
	for _, scope := range [][2]string{{testTenant, testUserB}, {"ten-20260101T000000Z-bbbbbbbb", testUserA}} {
		if _, err := svc.GetConversation(ctx, scope[0], scope[1], convID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("GetConversation out of scope err = %v, want ErrNotFound", err)
		}
		if list, err := svc.ListConversations(ctx, scope[0], scope[1]); err != nil || len(list) != 0 {
			t.Fatalf("ListConversations out of scope = %v err=%v", list, err)
		}
		if _, err := svc.SendMessage(ctx, scope[0], scope[1], convID, "hijack"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("SendMessage out of scope err = %v, want ErrNotFound", err)
		}
		if err := svc.DeleteConversation(ctx, scope[0], scope[1], convID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("DeleteConversation out of scope err = %v, want ErrNotFound", err)
		}
	}
	if err := svc.DeleteConversation(ctx, testTenant, testUserA, convID); err != nil {
		t.Fatalf("owner DeleteConversation: %v", err)
	}
	if _, err := svc.GetConversation(ctx, testTenant, testUserA, convID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetConversation after delete err = %v, want ErrNotFound", err)
	}
	if list, _ := svc.ListConversations(ctx, testTenant, testUserA); len(list) != 0 {
		t.Fatalf("list after delete = %+v", list)
	}
}

func TestServiceSendMessageValidation(t *testing.T) {
	store := newMemStore()
	chat := &fakeChat{reply: ChatReply{Content: "ok", Model: "m"}}
	svc := NewService(store, chat, nil)
	ctx := context.Background()
	for _, tc := range []struct{ name, convID, content string }{
		{"blank", "", "   "},
		{"too long", "", strings.Repeat("a", MaxUserContentRunes+1)},
		{"bad conversation id", "not-a-conv", "hello"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.SendMessage(ctx, testTenant, testUserA, tc.convID, tc.content)
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
	if chat.calls != 0 {
		t.Fatalf("model called %d times on invalid input", chat.calls)
	}
	if len(store.convs) != 0 {
		t.Fatalf("invalid input created conversations: %+v", store.convs)
	}
}

func TestServiceTranscribe(t *testing.T) {
	stt := &fakeSTT{tr: Transcript{Text: "  hello market  ", Language: "en", Duration: 1.5, Model: "small.en"}}
	svc := NewService(newMemStore(), nil, stt)
	tr, err := svc.Transcribe(context.Background(), "upload.webm", "audio/webm", []byte("audio-bytes"))
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if tr.Text != "hello market" {
		t.Fatalf("text = %q", tr.Text)
	}
	if stt.calls != 1 || string(stt.audio) != "audio-bytes" || stt.filename != "upload.webm" || stt.mime != "audio/webm" {
		t.Fatalf("stt received calls=%d audio=%q filename=%q mime=%q", stt.calls, stt.audio, stt.filename, stt.mime)
	}

	if _, err := NewService(newMemStore(), nil, nil).Transcribe(context.Background(), "a.webm", "audio/webm", []byte("x")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("nil stt err = %v, want ErrUnavailable", err)
	}
	if _, err := svc.Transcribe(context.Background(), "a.webm", "audio/webm", nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty audio err = %v, want ErrInvalid", err)
	}
	big := make([]byte, MaxAudioBytes+1)
	if _, err := svc.Transcribe(context.Background(), "a.webm", "audio/webm", big); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversize audio err = %v, want ErrInvalid", err)
	}
	upstream := NewService(newMemStore(), nil, &fakeSTT{err: errors.New("boom")})
	if _, err := upstream.Transcribe(context.Background(), "a.webm", "audio/webm", []byte("x")); !errors.Is(err, ErrUpstream) {
		t.Fatalf("upstream err = %v, want ErrUpstream", err)
	}
	empty := NewService(newMemStore(), nil, &fakeSTT{tr: Transcript{Text: "   "}})
	if _, err := empty.Transcribe(context.Background(), "a.webm", "audio/webm", []byte("x")); !errors.Is(err, ErrNoSpeech) {
		t.Fatalf("empty transcript err = %v, want ErrNoSpeech", err)
	}
}
