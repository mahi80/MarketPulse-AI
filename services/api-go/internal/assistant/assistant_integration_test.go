package assistant

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
)

func integrationStore(t *testing.T) (*Store, *Service, *fakeChat, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping PostgreSQL integration test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("database unreachable: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`DROP TABLE IF EXISTS assistant_feedback, assistant_memory, messages, conversations, sessions, memberships, users, tenants CASCADE`); err != nil {
		t.Fatalf("reset schema: %v", err)
	}
	if _, err := accounts.NewWithOptions(db, accounts.Options{Iterations: 1500, Rand: rand.Reader}); err != nil {
		t.Fatalf("accounts schema: %v", err)
	}
	store, err := NewStore(db)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	chat := &fakeChat{reply: ChatReply{Content: "What changed\nIntegration reply.", Model: "qwen-test"}}
	return store, NewService(store, chat, nil), chat, db
}

func registerUser(t *testing.T, db *sql.DB, email, name, tenant string) accounts.SessionBundle {
	t.Helper()
	acc, err := accounts.NewWithOptions(db, accounts.Options{Iterations: 1500, Rand: rand.Reader})
	if err != nil {
		t.Fatalf("accounts store: %v", err)
	}
	b, err := acc.Register(context.Background(), accounts.RegisterInput{
		Email: email, Name: name, Password: "password123", TenantName: tenant,
	})
	if err != nil {
		t.Fatalf("register %s: %v", email, err)
	}
	return b
}

func TestIntegrationAssistantConversationsScopedByTenantAndUser(t *testing.T) {
	store, svc, chat, db := integrationStore(t)
	ctx := context.Background()
	alice := registerUser(t, db, "alice@example.com", "Alice", "Alpha")
	bob := registerUser(t, db, "bob@example.com", "Bob", "Alpha")

	// Alice sends a message without a conversation id: one is created and titled.
	first, err := svc.SendMessage(ctx, alice.Account.Tenant.ID, alice.Account.User.ID, "", "Explain the NIFTY basis setup")
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	convID := first.Conversation.ID
	if !validConversationID(convID) || first.Source != "model" || first.Conversation.Title != "Explain the NIFTY basis setup" {
		t.Fatalf("first send = %+v", first)
	}
	if first.AssistantMessage.Model != "qwen-test" || len(first.AssistantMessage.Content) == 0 {
		t.Fatalf("assistant message = %+v", first.AssistantMessage)
	}
	if chat.calls != 1 || len(chat.got) < 2 || chat.got[0].Role != "system" {
		t.Fatalf("chat prompt calls=%d messages=%d", chat.calls, len(chat.got))
	}

	// Follow-up uses stored history and keeps the original title.
	second, err := svc.SendMessage(ctx, alice.Account.Tenant.ID, alice.Account.User.ID, convID, "What about uncertainty?")
	if err != nil {
		t.Fatalf("second SendMessage: %v", err)
	}
	if second.Conversation.Title != "Explain the NIFTY basis setup" || second.Conversation.MessageCount != 4 {
		t.Fatalf("second conversation = %+v", second.Conversation)
	}
	if len(chat.got) < 4 {
		t.Fatalf("follow-up prompt did not include history: %+v", chat.got)
	}

	detail, err := svc.GetConversation(ctx, alice.Account.Tenant.ID, alice.Account.User.ID, convID)
	if err != nil {
		t.Fatalf("GetConversation: %v", err)
	}
	if len(detail.Messages) != 4 || detail.Messages[0].Role != "user" || detail.Messages[1].Role != "assistant" ||
		detail.Messages[2].Role != "user" || detail.Messages[3].Role != "assistant" {
		t.Fatalf("message order = %+v", detail.Messages)
	}
	for _, m := range detail.Messages {
		if m.Role == "assistant" && !strings.Contains(m.Content, Disclaimer) {
			t.Fatalf("stored assistant message missing disclaimer: %q", m.Content)
		}
	}

	// Bob in the same tenant sees nothing and cannot touch Alice's conversation.
	if list, err := svc.ListConversations(ctx, bob.Account.Tenant.ID, bob.Account.User.ID); err != nil || len(list) != 0 {
		t.Fatalf("bob list = %+v err=%v", list, err)
	}
	if _, err := svc.GetConversation(ctx, bob.Account.Tenant.ID, bob.Account.User.ID, convID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob get err = %v, want ErrNotFound", err)
	}
	if _, err := svc.SendMessage(ctx, bob.Account.Tenant.ID, bob.Account.User.ID, convID, "hijack"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob send err = %v, want ErrNotFound", err)
	}
	if err := svc.DeleteConversation(ctx, bob.Account.Tenant.ID, bob.Account.User.ID, convID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob delete err = %v, want ErrNotFound", err)
	}

	// Alice's conversation in another workspace is isolated as well.
	acc, err := accounts.NewWithOptions(db, accounts.Options{Iterations: 1500, Rand: rand.Reader})
	if err != nil {
		t.Fatalf("accounts store: %v", err)
	}
	beta, err := acc.CreateTenant(ctx, alice.Account.User.ID, "Beta")
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	if list, err := svc.ListConversations(ctx, beta.ID, alice.Account.User.ID); err != nil || len(list) != 0 {
		t.Fatalf("beta list = %+v err=%v", list, err)
	}
	if _, err := svc.GetConversation(ctx, beta.ID, alice.Account.User.ID, convID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("beta get err = %v, want ErrNotFound", err)
	}
	// The tenant in the context must match, not just the user.
	if _, err := svc.GetConversation(ctx, bob.Account.Tenant.ID, alice.Account.User.ID, convID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong-tenant same-user get err = %v, want ErrNotFound", err)
	}

	// Unknown conversation IDs and invalid IDs are rejected.
	if _, err := svc.GetConversation(ctx, alice.Account.Tenant.ID, alice.Account.User.ID, "conv-20260101T000000Z-deadbeef"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown conversation err = %v, want ErrNotFound", err)
	}
	if _, err := svc.GetConversation(ctx, alice.Account.Tenant.ID, alice.Account.User.ID, "../bad"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid conversation id err = %v, want ErrInvalid", err)
	}

	// Deleting cascades messages.
	if err := svc.DeleteConversation(ctx, alice.Account.Tenant.ID, alice.Account.User.ID, convID); err != nil {
		t.Fatalf("DeleteConversation: %v", err)
	}
	var remaining int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM messages WHERE conversation_id = $1`, convID).Scan(&remaining); err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("messages not cascaded: %d remain", remaining)
	}

	// Fallback path still stores both turns when the model fails.
	failing := NewService(store, &fakeChat{err: errors.New("down")}, nil)
	res, err := failing.SendMessage(ctx, alice.Account.Tenant.ID, alice.Account.User.ID, "", "Will this fallback?")
	if err != nil {
		t.Fatalf("fallback SendMessage: %v", err)
	}
	if res.Source != "fallback" || res.Conversation.MessageCount != 2 {
		t.Fatalf("fallback result = %+v", res)
	}
	list, err := svc.ListConversations(ctx, alice.Account.Tenant.ID, alice.Account.User.ID)
	if err != nil || len(list) != 1 || list[0].MessageCount != 2 {
		t.Fatalf("list after fallback = %+v err=%v", list, err)
	}
}

func TestIntegrationAssistantFeedbackAndMemorySQL(t *testing.T) {
	store, svc, chat, db := integrationStore(t)
	ctx := context.Background()
	alice := registerUser(t, db, "alice@example.com", "Alice", "Alpha")
	bob := registerUser(t, db, "bob@example.com", "Bob", "Alpha")
	tenantID := alice.Account.Tenant.ID
	userID := alice.Account.User.ID

	// Memory round-trip, scope isolation and prompt injection warning.
	note, err := store.CreateMemory(ctx, tenantID, userID, "Use STT cost assumptions for delivery strategies")
	if err != nil {
		t.Fatalf("CreateMemory: %v", err)
	}
	if _, err := store.CreateMemory(ctx, tenantID, bob.Account.User.ID, "Bob private note"); err != nil {
		t.Fatalf("Bob CreateMemory: %v", err)
	}
	if list, err := store.ListMemory(ctx, tenantID, userID); err != nil || len(list) != 1 || list[0].ID != note.ID {
		t.Fatalf("alice memory = %+v err=%v", list, err)
	}
	if _, err := store.UpdateMemory(ctx, tenantID, bob.Account.User.ID, note.ID, "hijack"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob update alice memory err = %v, want ErrNotFound", err)
	}
	updated, err := store.UpdateMemory(ctx, tenantID, userID, note.ID, "Use STT cost assumptions and verify liquidity")
	if err != nil || updated.Content != "Use STT cost assumptions and verify liquidity" {
		t.Fatalf("UpdateMemory = %+v err=%v", updated, err)
	}

	first, err := svc.SendMessage(ctx, tenantID, userID, "", "Help me review cost assumptions")
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if chat.calls != 1 || !strings.Contains(chat.got[0].Content, "Use STT cost assumptions and verify liquidity") ||
		strings.Contains(chat.got[0].Content, "Bob private note") {
		t.Fatalf("system prompt memory = %q", chat.got[0].Content)
	}
	if first.AssistantMessage.PromptVersion != PromptVersion || first.AssistantMessage.Source != "model" || first.AssistantMessage.Model != "qwen-test" {
		t.Fatalf("assistant trace = %+v", first.AssistantMessage)
	}

	// Feedback upsert and scoping on real rows.
	fb, err := svc.SubmitFeedback(ctx, tenantID, userID, first.AssistantMessage.ID, "up", "helpful")
	if err != nil {
		t.Fatalf("SubmitFeedback: %v", err)
	}
	if fb.MessageID != first.AssistantMessage.ID || fb.ConversationID != first.Conversation.ID || fb.Rating != "up" {
		t.Fatalf("feedback = %+v", fb)
	}
	fb2, err := svc.SubmitFeedback(ctx, tenantID, userID, first.AssistantMessage.ID, "down", "needs citations")
	if err != nil {
		t.Fatalf("SubmitFeedback update: %v", err)
	}
	if fb2.ID != fb.ID || fb2.Rating != "down" || fb2.Reason != "needs citations" {
		t.Fatalf("updated feedback = %+v original=%+v", fb2, fb)
	}
	if _, err := svc.SubmitFeedback(ctx, tenantID, bob.Account.User.ID, first.AssistantMessage.ID, "up", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob feedback err = %v, want ErrNotFound", err)
	}
	detail, err := svc.GetConversation(ctx, tenantID, userID, first.Conversation.ID)
	if err != nil {
		t.Fatalf("GetConversation: %v", err)
	}
	if detail.Messages[1].Feedback == nil || detail.Messages[1].Feedback.Rating != "down" || detail.Messages[1].Source != "model" {
		t.Fatalf("detail assistant message = %+v", detail.Messages[1])
	}
	if detail.Messages[0].Feedback != nil || detail.Messages[0].PromptVersion != "" {
		t.Fatalf("detail user message = %+v", detail.Messages[0])
	}

	// Deleting the conversation cascades feedback and memory stays.
	if err := store.DeleteConversation(ctx, tenantID, userID, first.Conversation.ID); err != nil {
		t.Fatalf("DeleteConversation: %v", err)
	}
	var feedbackCount int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM assistant_feedback WHERE message_id = $1`, first.AssistantMessage.ID).Scan(&feedbackCount); err != nil {
		t.Fatalf("count feedback: %v", err)
	}
	if feedbackCount != 0 {
		t.Fatalf("feedback not cascaded: %d remain", feedbackCount)
	}
	if err := store.DeleteMemory(ctx, tenantID, userID, note.ID); err != nil {
		t.Fatalf("DeleteMemory: %v", err)
	}
	if list, err := store.ListMemory(ctx, tenantID, userID); err != nil || len(list) != 0 {
		t.Fatalf("memory after delete = %+v err=%v", list, err)
	}
}
