package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
)

func decodeAuditEvents(t *testing.T, raw string) []audit.Event {
	t.Helper()
	var out []audit.Event
	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev audit.Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("decode audit line %q: %v", line, err)
		}
		out = append(out, ev)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func findAuditEvent(t *testing.T, events []audit.Event, action string) audit.Event {
	t.Helper()
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Action == action {
			return events[i]
		}
	}
	t.Fatalf("audit event %q not found in %+v", action, events)
	return audit.Event{}
}

func TestAuditAttributionUsesSessionDerivedTenantAndResource(t *testing.T) {
	s, auditBuf, _ := accountServer(t, authConfig(t, ""))
	owner := testAccountContext(accounts.RoleOwner)
	store := &fakeAccountStore{}
	store.sessionFn = func(_ context.Context, token string) (accounts.AuthContext, error) {
		if token == "owner-token" {
			return owner, nil
		}
		return accounts.AuthContext{}, accounts.ErrUnauthenticated
	}
	store.addMemberFn = func(context.Context, string, string, string, string) (accounts.Member, error) {
		return accounts.Member{UserID: "usr-20261228T100000Z-ffffffff", Email: "member@example.com", Role: "member"}, nil
	}
	s.accounts = store
	h := s.Handler()

	rec := jsonRequest(t, h, http.MethodPost, "/api/v1/watchlists",
		`{"name":"core","symbols":["RELIANCE"]}`, "owner-token", "", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("watchlist create status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/members",
		`{"email":"member@example.com","role":"member"}`, "owner-token", "", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("member add status=%d body=%s", rec.Code, rec.Body.String())
	}

	events := decodeAuditEvents(t, auditBuf.String())
	wl := findAuditEvent(t, events, "watchlist_created")
	if wl.TenantID != owner.Tenant.ID || wl.Actor != owner.User.Email || wl.Resource != "POST /api/v1/watchlists" {
		t.Fatalf("watchlist audit event = %+v, want tenant=%q actor=%q resource=POST /api/v1/watchlists", wl, owner.Tenant.ID, owner.User.Email)
	}
	member := findAuditEvent(t, events, "member_added")
	if member.TenantID != owner.Tenant.ID || member.Actor != owner.User.Email || member.Resource != "POST /api/v1/account/members" {
		t.Fatalf("member audit event = %+v, want tenant=%q actor=%q", member, owner.Tenant.ID, owner.User.Email)
	}
}

func TestAuditAttributionUsesManagedAPIKeyTenant(t *testing.T) {
	cfg := authConfig(t, "")
	cfg.AllowMultiTenant = true
	s, auditBuf, _ := authTestServer(t, cfg)
	const secret = "mpk_managed-write-secret-0123456789abcdef"
	const keyTenant = "ten-20261228T100000Z-cccccccc"
	store := &fakeAPIKeyStore{authFn: func(_ context.Context, raw string) (accounts.APIKeyPrincipal, bool, error) {
		if raw == secret {
			return accounts.APIKeyPrincipal{
				KeyID: "key-20261228T100000Z-12345678", TenantID: keyTenant,
				Actor: "desk-writer", Scope: accounts.ScopeWrite,
			}, true, nil
		}
		return accounts.APIKeyPrincipal{}, false, nil
	}}
	s.accounts = store
	h := s.Handler()

	rec := authedRequest(t, h, http.MethodPost, "/api/v1/watchlists",
		"Authorization", "Bearer "+secret,
		`{"name":"desk","symbols":["TCS"]}`, "application/json")
	if rec.Code != http.StatusCreated {
		t.Fatalf("managed key watchlist create status=%d body=%s", rec.Code, rec.Body.String())
	}
	ev := findAuditEvent(t, decodeAuditEvents(t, auditBuf.String()), "watchlist_created")
	if ev.TenantID != keyTenant || ev.Actor != "desk-writer" || ev.Resource != "POST /api/v1/watchlists" {
		t.Fatalf("managed key audit event = %+v, want tenant=%q actor=desk-writer", ev, keyTenant)
	}
}

func TestAuditStaticAPIKeyHasNoTenantAttribution(t *testing.T) {
	s, auditBuf, _ := authTestServer(t, authConfig(t, testAPIKeys))
	h := s.Handler()
	rec := authedRequest(t, h, http.MethodPost, "/api/v1/watchlists",
		"Authorization", "Bearer "+testReadSecret,
		`{"name":"reader","symbols":["RELIANCE"]}`, "application/json")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("static read key write status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Static keys are not workspace-bound: the 403 path emits no mutation audit
	// event and no request-supplied tenant can claim an attribution.
	for _, ev := range decodeAuditEvents(t, auditBuf.String()) {
		if ev.TenantID != "" {
			t.Fatalf("static key audit event unexpectedly attributed to tenant: %+v", ev)
		}
	}
}
