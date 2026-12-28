package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/assistant"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
)

const sessionCookieName = "mp_session"

// emailAuditTag avoids writing raw login identifiers into failure audit records
// while still allowing operators to correlate repeated attempts per account.
func emailAuditTag(email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return "acct=" + hex.EncodeToString(sum[:6])
}

func writeRateLimited(w http.ResponseWriter, retry time.Duration) {
	secs := int(retry.Seconds())
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too many authentication attempts; try again later"})
}

// AccountStore is the account capability the HTTP server depends on.
// *accounts.Store implements it in production; tests substitute fakes.
type AccountStore interface {
	Register(ctx context.Context, in accounts.RegisterInput) (accounts.SessionBundle, error)
	Login(ctx context.Context, email, password string) (accounts.SessionBundle, error)
	Logout(ctx context.Context, rawToken string) error
	SessionByToken(ctx context.Context, rawToken string) (accounts.AuthContext, error)
	CreateTenant(ctx context.Context, userID, name string) (accounts.Tenant, error)
	SwitchTenant(ctx context.Context, rawToken, tenantID string) error
	ListMembers(ctx context.Context, tenantID string) ([]accounts.Member, error)
	AddMember(ctx context.Context, tenantID, actorRole, email, role string) (accounts.Member, error)
	UpdateMemberRole(ctx context.Context, tenantID, actorRole, targetUserID, newRole string) (accounts.Member, error)
	RemoveMember(ctx context.Context, tenantID, actorRole, targetUserID string) error
	Ping(ctx context.Context) error
}

// AssistantService is the conversation/model/STT capability the HTTP server
// depends on. *assistant.Service implements it in production.
type AssistantService interface {
	CreateConversation(ctx context.Context, tenantID, userID, title string) (assistant.Conversation, error)
	ListConversations(ctx context.Context, tenantID, userID string) ([]assistant.Conversation, error)
	GetConversation(ctx context.Context, tenantID, userID, id string) (assistant.ConversationDetail, error)
	DeleteConversation(ctx context.Context, tenantID, userID, id string) error
	SendMessage(ctx context.Context, tenantID, userID, conversationID, content string) (assistant.SendResult, error)
	Transcribe(ctx context.Context, filename, contentType string, audio []byte) (assistant.Transcript, error)
	SubmitFeedback(ctx context.Context, tenantID, userID, messageID, rating, reason string) (assistant.Feedback, error)
	ListMemory(ctx context.Context, tenantID, userID string) ([]assistant.Memory, error)
	CreateMemory(ctx context.Context, tenantID, userID, content string) (assistant.Memory, error)
	UpdateMemory(ctx context.Context, tenantID, userID, id, content string) (assistant.Memory, error)
	DeleteMemory(ctx context.Context, tenantID, userID, id string) error
}

type accountContextKey struct{}
type sessionTokenContextKey struct{}

func accountFrom(r *http.Request) (accounts.AuthContext, bool) {
	if r == nil {
		return accounts.AuthContext{}, false
	}
	ac, ok := r.Context().Value(accountContextKey{}).(accounts.AuthContext)
	return ac, ok
}

func sessionTokenFrom(r *http.Request) (string, bool) {
	if r == nil {
		return "", false
	}
	token, ok := r.Context().Value(sessionTokenContextKey{}).(string)
	return token, ok && token != ""
}

type accountPayload struct {
	User        accounts.User         `json:"user"`
	Tenant      accounts.Tenant       `json:"tenant"`
	Role        string                `json:"role"`
	Memberships []accounts.Membership `json:"memberships"`
}

func payloadForAccount(ac accounts.AuthContext) accountPayload {
	memberships := ac.Memberships
	if memberships == nil {
		memberships = []accounts.Membership{}
	}
	return accountPayload{User: ac.User, Tenant: ac.Tenant, Role: ac.Role, Memberships: memberships}
}

type accountRegisterRequest struct {
	Email      string `json:"email"`
	Name       string `json:"name"`
	Password   string `json:"password"`
	TenantName string `json:"tenant_name"`
}

type accountLoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type tenantCreateRequest struct {
	Name string `json:"name"`
}

type tenantSwitchRequest struct {
	TenantID string `json:"tenant_id"`
}

type memberAddRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

type memberUpdateRequest struct {
	Role string `json:"role"`
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	maxAge := int(time.Until(expires).Seconds())
	if maxAge <= 0 {
		maxAge = 1
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   strings.EqualFold(strings.TrimSpace(s.cfg.Env), "production"),
		SameSite: http.SameSiteLaxMode,
		Expires:  expires,
		MaxAge:   maxAge,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   strings.EqualFold(strings.TrimSpace(s.cfg.Env), "production"),
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(1, 0).UTC(),
		MaxAge:   -1,
	})
}

// appendAuditEvent is used by handlers with an already-built event. It fills
// trusted server-derived attribution the caller did not set: Actor from the
// authenticated principal, TenantID from the session/workspace-bound API key,
// and Resource from the request method and path.
func (s *Server) appendAuditEvent(w http.ResponseWriter, r *http.Request, ev audit.Event) bool {
	if s.audit == nil {
		return true
	}
	if strings.TrimSpace(ev.Actor) == "" {
		ev.Actor = actorFor(r)
	}
	if strings.TrimSpace(ev.TenantID) == "" {
		ev.TenantID = tenantIDFor(r)
	}
	if strings.TrimSpace(ev.Resource) == "" && r != nil && r.URL != nil {
		ev.Resource = r.Method + " " + r.URL.Path
	}
	if err := s.audit.Append(ev); err != nil {
		if s.log != nil {
			s.log.Error("audit_append_failed", "action", ev.Action, "actor", ev.Actor, "err", err)
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "audit logging failed; operation is not confirmed successful",
			"code":  "audit_persist_failed",
		})
		return false
	}
	return true
}

// appendAudit records a required security/audit event. A nil logger is treated
// as an unconfigured optional sink (tests, local runs); when a logger is
// configured, a persistence failure is returned so the caller can refuse to
// report the operation as fully successful.
func (s *Server) appendAudit(actor, action, detail string) error {
	if s.audit == nil {
		return nil
	}
	if err := s.audit.Append(audit.Event{Actor: actor, Action: action, Detail: detail}); err != nil {
		if s.log != nil {
			s.log.Error("audit_append_failed", "action", action, "actor", actor, "err", err)
		}
		return err
	}
	return nil
}

// appendAuditOrFailFor persists a required audit event correlated with the
// authenticated request's tenant and endpoint resource.
func (s *Server) appendAuditOrFailFor(w http.ResponseWriter, r *http.Request, actor, action, detail string) bool {
	return s.appendAuditEvent(w, r, audit.Event{Actor: actor, Action: action, Detail: detail})
}

// revokeSessionAfterAuditFailure best-effort revokes a newly issued session
// when the required audit event cannot be persisted, so a client that received
// an error response never holds a usable session token.
func (s *Server) revokeSessionAfterAuditFailure(r *http.Request, token, operation string) {
	if s.accounts == nil || strings.TrimSpace(token) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()
	if err := s.accounts.Logout(ctx, token); err != nil && s.log != nil {
		s.log.Error("session_revoke_after_audit_failure", "operation", operation, "err", err)
	}
}

func (s *Server) writeAccountError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, accounts.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	case errors.Is(err, accounts.ErrConflict):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
	case errors.Is(err, accounts.ErrSingleTenant):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
	case errors.Is(err, accounts.ErrInvalidCredentials), errors.Is(err, accounts.ErrUnauthenticated):
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error()})
	case errors.Is(err, accounts.ErrForbidden):
		writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
	case errors.Is(err, accounts.ErrUserNotFound), errors.Is(err, accounts.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	default:
		if s.log != nil {
			s.log.Error("account_operation_failed", "err", err)
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "account operation failed"})
	}
}

func (s *Server) requireAccountsConfigured(w http.ResponseWriter) bool {
	if s.accounts == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "accounts unavailable: DATABASE_URL not configured"})
		return false
	}
	return true
}

func (s *Server) requireAccount(w http.ResponseWriter, r *http.Request) (accounts.AuthContext, string, bool) {
	if !s.requireAccountsConfigured(w) {
		return accounts.AuthContext{}, "", false
	}
	ac, ok := accountFrom(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "login required"})
		return accounts.AuthContext{}, "", false
	}
	token, _ := sessionTokenFrom(r)
	if token == "" {
		if c, err := r.Cookie(sessionCookieName); err == nil {
			token = c.Value
		}
	}
	return ac, token, true
}

func (s *Server) handleAccountRegister(w http.ResponseWriter, r *http.Request) {
	if !s.requireAccountsConfigured(w) {
		return
	}
	var req accountRegisterRequest
	if err := decodeReviewJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	src := s.clientSource(r)
	acctKey := "acct:" + strings.ToLower(strings.TrimSpace(req.Email))
	srcKey := "src:" + src
	if blocked, retry := s.registerLimit.Blocked(srcKey); blocked {
		_ = s.appendAudit("anonymous", "account_register_rate_limited", "source="+src+" "+emailAuditTag(req.Email))
		writeRateLimited(w, retry)
		return
	}
	if blocked, retry := s.registerLimit.Blocked(acctKey); blocked {
		_ = s.appendAudit("anonymous", "account_register_rate_limited", "source="+src+" "+emailAuditTag(req.Email))
		writeRateLimited(w, retry)
		return
	}
	if !s.cfg.AllowMultiTenant {
		if inv, ok := s.accounts.(tenantInventory); ok {
			count, err := inv.CountTenants(r.Context())
			if err != nil {
				if s.log != nil {
					s.log.Error("tenant_policy_count_failed", "err", err)
				}
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "workspace policy check failed"})
				return
			}
			if count > 0 {
				s.writeAccountError(w, accounts.ErrSingleTenant)
				return
			}
		}
	}
	bundle, err := s.accounts.Register(r.Context(), accounts.RegisterInput{
		Email:      req.Email,
		Name:       req.Name,
		Password:   req.Password,
		TenantName: req.TenantName,
	})
	if err != nil {
		_, _ = s.registerLimit.Fail(srcKey)
		_, _ = s.registerLimit.Fail(acctKey)
		_ = s.appendAudit("anonymous", "account_register_failed", "reason=rejected source="+src+" "+emailAuditTag(req.Email))
		s.writeAccountError(w, err)
		return
	}
	s.registerLimit.Success(srcKey)
	s.registerLimit.Success(acctKey)
	s.invalidateTenantPolicyCache()
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:    bundle.Account.User.Email,
		Action:   "account_registered",
		Detail:   "tenant_id=" + bundle.Account.Tenant.ID + " role=owner",
		TenantID: bundle.Account.Tenant.ID,
	}) {
		s.revokeSessionAfterAuditFailure(r, bundle.Token, "account_register")
		return
	}
	s.setSessionCookie(w, bundle.Token, bundle.ExpiresAt)
	writeJSON(w, http.StatusCreated, payloadForAccount(bundle.Account))
}

func (s *Server) handleAccountLogin(w http.ResponseWriter, r *http.Request) {
	if !s.requireAccountsConfigured(w) {
		return
	}
	var req accountLoginRequest
	if err := decodeReviewJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	src := s.clientSource(r)
	acctKey := "acct:" + strings.ToLower(strings.TrimSpace(req.Email))
	srcKey := "src:" + src
	if blocked, retry := s.loginLimiter.Blocked(srcKey); blocked {
		_ = s.appendAudit("anonymous", "account_login_rate_limited", "source="+src+" "+emailAuditTag(req.Email))
		writeRateLimited(w, retry)
		return
	}
	// Do not block on the account-wide bucket before verifying credentials: a
	// third party could otherwise lock the legitimate user out by guessing
	// wrong passwords. Correct credentials always succeed; the account-wide
	// bucket only throttles failed guesses.
	acctBlocked, acctRetry := s.loginLimiter.Blocked(acctKey)
	bundle, err := s.accounts.Login(r.Context(), req.Email, req.Password)
	if err != nil {
		_, _ = s.loginLimiter.Fail(srcKey)
		if !acctBlocked {
			_, _ = s.loginLimiter.Fail(acctKey)
		}
		_ = s.appendAudit("anonymous", "account_login_failed", "source="+src+" "+emailAuditTag(req.Email))
		if acctBlocked && errors.Is(err, accounts.ErrInvalidCredentials) {
			_ = s.appendAudit("anonymous", "account_login_rate_limited", "source="+src+" "+emailAuditTag(req.Email))
			writeRateLimited(w, acctRetry)
			return
		}
		s.writeAccountError(w, err)
		return
	}
	s.loginLimiter.Success(srcKey)
	s.loginLimiter.Success(acctKey)
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:    bundle.Account.User.Email,
		Action:   "account_login",
		Detail:   "tenant_id=" + bundle.Account.Tenant.ID,
		TenantID: bundle.Account.Tenant.ID,
	}) {
		s.revokeSessionAfterAuditFailure(r, bundle.Token, "account_login")
		return
	}
	s.setSessionCookie(w, bundle.Token, bundle.ExpiresAt)
	writeJSON(w, http.StatusOK, payloadForAccount(bundle.Account))
}

func (s *Server) handleAccountLogout(w http.ResponseWriter, r *http.Request) {
	ac, token, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	if err := s.accounts.Logout(r.Context(), token); err != nil {
		s.writeAccountError(w, err)
		return
	}
	s.clearSessionCookie(w)
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "account_logout", "user_id="+ac.User.ID) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logged_out": true})
}

func (s *Server) handleAccountMe(w http.ResponseWriter, r *http.Request) {
	ac, _, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, payloadForAccount(ac))
}

func (s *Server) handleTenantCreate(w http.ResponseWriter, r *http.Request) {
	ac, token, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	if !s.cfg.AllowMultiTenant {
		s.writeAccountError(w, accounts.ErrSingleTenant)
		return
	}
	var req tenantCreateRequest
	if err := decodeReviewJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	tenant, err := s.accounts.CreateTenant(r.Context(), ac.User.ID, req.Name)
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	s.invalidateTenantPolicyCache()
	if err := s.accounts.SwitchTenant(r.Context(), token, tenant.ID); err != nil {
		s.writeAccountError(w, err)
		return
	}
	updated, err := s.accounts.SessionByToken(r.Context(), token)
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:    ac.User.Email,
		Action:   "tenant_created",
		Detail:   "tenant_id=" + tenant.ID + " name=" + tenant.Name,
		TenantID: tenant.ID,
	}) {
		return
	}
	writeJSON(w, http.StatusCreated, payloadForAccount(updated))
}

func (s *Server) handleTenantSwitch(w http.ResponseWriter, r *http.Request) {
	ac, token, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	var req tenantSwitchRequest
	if err := decodeReviewJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.accounts.SwitchTenant(r.Context(), token, strings.TrimSpace(req.TenantID)); err != nil {
		s.writeAccountError(w, err)
		return
	}
	updated, err := s.accounts.SessionByToken(r.Context(), token)
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:    ac.User.Email,
		Action:   "tenant_switched",
		Detail:   "tenant_id=" + updated.Tenant.ID,
		TenantID: updated.Tenant.ID,
	}) {
		return
	}
	writeJSON(w, http.StatusOK, payloadForAccount(updated))
}

func (s *Server) handleMemberList(w http.ResponseWriter, r *http.Request) {
	ac, _, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	members, err := s.accounts.ListMembers(r.Context(), ac.Tenant.ID)
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": members, "count": len(members), "tenant_id": ac.Tenant.ID})
}

func (s *Server) handleMemberAdd(w http.ResponseWriter, r *http.Request) {
	ac, _, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	var req memberAddRequest
	if err := decodeReviewJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	member, err := s.accounts.AddMember(r.Context(), ac.Tenant.ID, ac.Role, req.Email, strings.TrimSpace(req.Role))
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "member_added", "tenant_id="+ac.Tenant.ID+" user_id="+member.UserID+" role="+member.Role) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"member": member})
}

func (s *Server) handleMemberUpdate(w http.ResponseWriter, r *http.Request) {
	ac, _, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	targetID := strings.TrimSpace(r.PathValue("userId"))
	var req memberUpdateRequest
	if err := decodeReviewJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	member, err := s.accounts.UpdateMemberRole(r.Context(), ac.Tenant.ID, ac.Role, targetID, strings.TrimSpace(req.Role))
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "member_updated", "tenant_id="+ac.Tenant.ID+" user_id="+member.UserID+" role="+member.Role) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"member": member})
}

func (s *Server) handleMemberDelete(w http.ResponseWriter, r *http.Request) {
	ac, _, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	targetID := strings.TrimSpace(r.PathValue("userId"))
	if err := s.accounts.RemoveMember(r.Context(), ac.Tenant.ID, ac.Role, targetID); err != nil {
		s.writeAccountError(w, err)
		return
	}
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "member_removed", "tenant_id="+ac.Tenant.ID+" user_id="+targetID) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": targetID})
}
