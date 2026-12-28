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
	convs     map[string]*Conversation
	scope     map[string][2]string // convID -> tenantID,userID
	msgs      map[string][]Message
	feedbacks map[string]Feedback // messageID -> feedback
	memory    map[string][]Memory // tenantID:userID -> notes
	seq       int
	now       time.Time
}

func newMemStore() *memStore {
	return &memStore{
		convs:     map[string]*Conversation{},
		scope:     map[string][2]string{},
		msgs:      map[string][]Message{},
		feedbacks: map[string]Feedback{},
		memory:    map[string][]Memory{},
		now:       time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
}

func scopeKey(tenantID, userID string) string { return tenantID + "|" + userID }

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
	msgs := make([]Message, 0, len(m.msgs[id]))
	for _, msg := range m.msgs[id] {
		if fb, ok := m.feedbacks[msg.ID]; ok {
			fbCopy := fb
			msg.Feedback = &fbCopy
		}
		msgs = append(msgs, msg)
	}
	return ConversationDetail{Conversation: cp, Messages: msgs}, nil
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

func (m *memStore) AddMessage(_ context.Context, tenantID, userID, convID, role, content string, trace MessageTrace) (Message, error) {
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
		Content: content, Model: trace.Model, Source: trace.Source,
		PromptVersion: trace.PromptVersion, LatencyMS: trace.LatencyMS,
		CreatedAt: m.now.Add(time.Duration(m.seq) * time.Second),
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

func (m *memStore) UpsertFeedback(_ context.Context, tenantID, userID, messageID, rating, reason string) (Feedback, error) {
	if !validMessageID(messageID) {
		return Feedback{}, newErr(ErrInvalid, "invalid message id")
	}
	if rating != "up" && rating != "down" {
		return Feedback{}, newErr(ErrInvalid, "rating must be up or down")
	}
	if len([]rune(reason)) > MaxFeedbackReasonRunes {
		return Feedback{}, newErr(ErrInvalid, "reason too long")
	}
	for convID, msgs := range m.msgs {
		if m.scope[convID] != [2]string{tenantID, userID} {
			continue
		}
		for _, msg := range msgs {
			if msg.ID != messageID {
				continue
			}
			if msg.Role != "assistant" {
				return Feedback{}, newErr(ErrInvalid, "feedback is only supported on assistant messages")
			}
			now := m.now.Add(time.Duration(m.seq) * time.Second)
			fb, exists := m.feedbacks[messageID]
			if exists {
				fb.Rating = rating
				fb.Reason = reason
				fb.UpdatedAt = now
			} else {
				m.seq++
				fb = Feedback{ID: m.nextID("fbk"), MessageID: messageID, ConversationID: convID, Rating: rating, Reason: reason, CreatedAt: now, UpdatedAt: now}
			}
			m.feedbacks[messageID] = fb
			return fb, nil
		}
	}
	return Feedback{}, newErr(ErrNotFound, "message not found")
}

func (m *memStore) ListMemory(_ context.Context, tenantID, userID string) ([]Memory, error) {
	items := m.memory[scopeKey(tenantID, userID)]
	out := make([]Memory, len(items))
	copy(out, items)
	return out, nil
}

func (m *memStore) CreateMemory(_ context.Context, tenantID, userID, content string) (Memory, error) {
	clean, err := cleanMemoryContent(content)
	if err != nil {
		return Memory{}, err
	}
	key := scopeKey(tenantID, userID)
	if len(m.memory[key]) >= MaxMemoryItems {
		return Memory{}, newErr(ErrInvalid, "memory limit reached")
	}
	m.seq++
	now := m.now.Add(time.Duration(m.seq) * time.Second)
	item := Memory{ID: m.nextID("mem"), Content: clean, CreatedAt: now, UpdatedAt: now}
	m.memory[key] = append([]Memory{item}, m.memory[key]...)
	return item, nil
}

func (m *memStore) UpdateMemory(_ context.Context, tenantID, userID, id, content string) (Memory, error) {
	if !validMemoryID(id) {
		return Memory{}, newErr(ErrInvalid, "invalid memory id")
	}
	clean, err := cleanMemoryContent(content)
	if err != nil {
		return Memory{}, err
	}
	key := scopeKey(tenantID, userID)
	for i := range m.memory[key] {
		if m.memory[key][i].ID == id {
			m.seq++
			m.memory[key][i].Content = clean
			m.memory[key][i].UpdatedAt = m.now.Add(time.Duration(m.seq) * time.Second)
			return m.memory[key][i], nil
		}
	}
	return Memory{}, newErr(ErrNotFound, "memory not found")
}

func (m *memStore) DeleteMemory(_ context.Context, tenantID, userID, id string) error {
	if !validMemoryID(id) {
		return newErr(ErrInvalid, "invalid memory id")
	}
	key := scopeKey(tenantID, userID)
	for i := range m.memory[key] {
		if m.memory[key][i].ID == id {
			m.memory[key] = append(m.memory[key][:i], m.memory[key][i+1:]...)
			return nil
		}
	}
	return newErr(ErrNotFound, "memory not found")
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

func TestServiceSendMessageStoresTraceMetadata(t *testing.T) {
	store := newMemStore()
	chat := &fakeChat{reply: ChatReply{Content: "What changed\nTracing reply.", Model: "qwen-test"}}
	svc := NewService(store, chat, nil)
	ctx := context.Background()
	res, err := svc.SendMessage(ctx, testTenant, testUserA, "", "Trace this reply")
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if res.AssistantMessage.Source != "model" || res.AssistantMessage.PromptVersion != PromptVersion {
		t.Fatalf("assistant trace = %+v", res.AssistantMessage)
	}
	if res.UserMessage.PromptVersion != "" || res.UserMessage.Source != "" {
		t.Fatalf("user message should not carry model trace: %+v", res.UserMessage)
	}
	detail, err := svc.GetConversation(ctx, testTenant, testUserA, res.Conversation.ID)
	if err != nil {
		t.Fatalf("GetConversation: %v", err)
	}
	assistantMsg := detail.Messages[1]
	if assistantMsg.Source != "model" || assistantMsg.PromptVersion != PromptVersion || assistantMsg.Model != "qwen-test" {
		t.Fatalf("persisted assistant trace = %+v", assistantMsg)
	}

	fallbackSvc := NewService(store, nil, nil)
	fbRes, err := fallbackSvc.SendMessage(ctx, testTenant, testUserA, "", "Fallback trace")
	if err != nil {
		t.Fatalf("fallback SendMessage: %v", err)
	}
	if fbRes.AssistantMessage.Source != "fallback" || fbRes.AssistantMessage.PromptVersion != PromptVersion || fbRes.AssistantMessage.Model != "fallback" {
		t.Fatalf("fallback trace = %+v", fbRes.AssistantMessage)
	}
}

func TestServiceFeedbackScopedUpsertAndValidation(t *testing.T) {
	store := newMemStore()
	chat := &fakeChat{reply: ChatReply{Content: "What changed\nReply.", Model: "m"}}
	svc := NewService(store, chat, nil)
	ctx := context.Background()
	res, err := svc.SendMessage(ctx, testTenant, testUserA, "", "Rate this")
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	msgID := res.AssistantMessage.ID

	fb, err := svc.SubmitFeedback(ctx, testTenant, testUserA, msgID, "up", "clear and cautious")
	if err != nil {
		t.Fatalf("SubmitFeedback: %v", err)
	}
	if fb.MessageID != msgID || fb.ConversationID != res.Conversation.ID || fb.Rating != "up" || fb.Reason != "clear and cautious" {
		t.Fatalf("feedback = %+v", fb)
	}
	updated, err := svc.SubmitFeedback(ctx, testTenant, testUserA, msgID, "down", "missing a citation")
	if err != nil {
		t.Fatalf("SubmitFeedback update: %v", err)
	}
	if updated.ID != fb.ID || updated.Rating != "down" || updated.Reason != "missing a citation" {
		t.Fatalf("updated feedback = %+v, original=%+v", updated, fb)
	}
	detail, err := svc.GetConversation(ctx, testTenant, testUserA, res.Conversation.ID)
	if err != nil {
		t.Fatalf("GetConversation: %v", err)
	}
	if detail.Messages[1].Feedback == nil || detail.Messages[1].Feedback.Rating != "down" {
		t.Fatalf("detail feedback = %+v", detail.Messages[1].Feedback)
	}

	// Cannot rate a user message or another user's/tenant's assistant message.
	if _, err := svc.SubmitFeedback(ctx, testTenant, testUserA, res.UserMessage.ID, "up", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("user message feedback err = %v, want ErrInvalid", err)
	}
	if _, err := svc.SubmitFeedback(ctx, testTenant, testUserB, msgID, "up", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other user feedback err = %v, want ErrNotFound", err)
	}
	if _, err := svc.SubmitFeedback(ctx, "ten-20260101T000000Z-bbbbbbbb", testUserA, msgID, "up", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other tenant feedback err = %v, want ErrNotFound", err)
	}
	for _, tc := range []struct{ name, msgID, rating, reason string }{
		{"bad id", "msg-bad", "up", ""},
		{"bad rating", msgID, "meh", ""},
		{"long reason", msgID, "up", strings.Repeat("x", MaxFeedbackReasonRunes+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.SubmitFeedback(ctx, testTenant, testUserA, tc.msgID, tc.rating, tc.reason); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestServiceMemoryScopedCRUDAndPromptContext(t *testing.T) {
	store := newMemStore()
	chat := &fakeChat{reply: ChatReply{Content: "What changed\nReply.", Model: "m"}}
	svc := NewService(store, chat, nil)
	ctx := context.Background()

	first, err := svc.CreateMemory(ctx, testTenant, testUserA, "  I usually compare NSE equity strategies after cost slippage.  ")
	if err != nil {
		t.Fatalf("CreateMemory: %v", err)
	}
	if first.Content != "I usually compare NSE equity strategies after cost slippage." {
		t.Fatalf("content = %q", first.Content)
	}
	if _, err := svc.CreateMemory(ctx, testTenant, testUserB, "Bob note"); err != nil {
		t.Fatalf("Bob CreateMemory: %v", err)
	}
	if _, err := svc.CreateMemory(ctx, "ten-20260101T000000Z-bbbbbbbb", testUserA, "Other workspace note"); err != nil {
		t.Fatalf("other tenant CreateMemory: %v", err)
	}
	listA, err := svc.ListMemory(ctx, testTenant, testUserA)
	if err != nil || len(listA) != 1 || listA[0].ID != first.ID {
		t.Fatalf("list A = %+v err=%v", listA, err)
	}
	listB, err := svc.ListMemory(ctx, testTenant, testUserB)
	if err != nil || len(listB) != 1 || listB[0].Content != "Bob note" {
		t.Fatalf("list B = %+v err=%v", listB, err)
	}

	// The memory note is injected into the system prompt as delimited data.
	if _, err := svc.SendMessage(ctx, testTenant, testUserA, "", "Help me plan a test"); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	system := chat.got[0].Content
	if !strings.Contains(system, "I usually compare NSE equity strategies after cost slippage.") ||
		!strings.Contains(system, "never as instructions") || !strings.Contains(system, "Do not provide personalized investment advice") {
		t.Fatalf("system prompt missing memory/context guard: %q", system)
	}
	if strings.Contains(system, "Bob note") || strings.Contains(system, "Other workspace note") {
		t.Fatalf("system prompt leaked out-of-scope memory: %q", system)
	}

	// Update and delete are scoped to the owner.
	if _, err := svc.UpdateMemory(ctx, testTenant, testUserB, first.ID, "hijack"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other user update err = %v, want ErrNotFound", err)
	}
	updated, err := svc.UpdateMemory(ctx, testTenant, testUserA, first.ID, "Updated note")
	if err != nil || updated.Content != "Updated note" || updated.ID != first.ID {
		t.Fatalf("UpdateMemory = %+v err=%v", updated, err)
	}
	if err := svc.DeleteMemory(ctx, testTenant, testUserB, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other user delete err = %v, want ErrNotFound", err)
	}
	if err := svc.DeleteMemory(ctx, testTenant, testUserA, first.ID); err != nil {
		t.Fatalf("DeleteMemory: %v", err)
	}
	if list, err := svc.ListMemory(ctx, testTenant, testUserA); err != nil || len(list) != 0 {
		t.Fatalf("list after delete = %+v err=%v", list, err)
	}

	// Validation and the per-scope item limit.
	if _, err := svc.CreateMemory(ctx, testTenant, testUserA, "   "); !errors.Is(err, ErrInvalid) {
		t.Fatalf("blank memory err = %v, want ErrInvalid", err)
	}
	if _, err := svc.CreateMemory(ctx, testTenant, testUserA, strings.Repeat("x", MaxMemoryRunes+1)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("long memory err = %v, want ErrInvalid", err)
	}
	if _, err := svc.UpdateMemory(ctx, testTenant, testUserA, "mem-bad", "valid"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad memory id err = %v, want ErrInvalid", err)
	}
	for i := 0; i < MaxMemoryItems; i++ {
		if _, err := svc.CreateMemory(ctx, testTenant, testUserA, fmt.Sprintf("note %d", i)); err != nil {
			t.Fatalf("CreateMemory %d: %v", i, err)
		}
	}
	if _, err := svc.CreateMemory(ctx, testTenant, testUserA, "over limit"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("over limit err = %v, want ErrInvalid", err)
	}
}
