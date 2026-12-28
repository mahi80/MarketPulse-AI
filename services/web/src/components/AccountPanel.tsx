import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { fmtDateTime } from "../format";
import type { AccountMember, AccountPayload } from "../types";

export type AccountMode = "login" | "register";

export interface LoginForm {
  email: string;
  password: string;
}

export interface RegisterForm {
  email: string;
  name: string;
  password: string;
  tenant_name: string;
}

export const EMPTY_LOGIN: LoginForm = { email: "", password: "" };
export const EMPTY_REGISTER: RegisterForm = {
  email: "",
  name: "",
  password: "",
  tenant_name: "",
};

const ROLE_ORDER = ["owner", "admin", "member", "viewer"] as const;

export function roleLabel(role: string): string {
  switch (role) {
    case "owner":
      return "Owner";
    case "admin":
      return "Admin";
    case "member":
      return "Member";
    case "viewer":
      return "Viewer";
    default:
      return role || "Unknown";
  }
}

/** Owners and admins can add, change and remove workspace members. */
export function canManageMembers(role: string): boolean {
  return role === "owner" || role === "admin";
}

/** Roles the signed-in actor may grant: owners grant any role, admins grant member/viewer. */
export function assignableRoles(actorRole: string): string[] {
  if (actorRole === "owner") return [...ROLE_ORDER];
  if (actorRole === "admin") return ["member", "viewer"];
  return [];
}

/** Mirrors the server rule: owners manage every role; admins manage member/viewer. */
export function canManageMember(actorRole: string, targetRole: string): boolean {
  if (actorRole === "owner") return ROLE_ORDER.includes(targetRole as (typeof ROLE_ORDER)[number]);
  if (actorRole === "admin") return targetRole === "member" || targetRole === "viewer";
  return false;
}

/** True when an API error simply means there is no active session (not a real failure). */
export function isSignedOutMessage(message: string): boolean {
  return /login required|invalid session|missing api key|invalid api key|unauthorized/i.test(message);
}

export interface AccountViewProps {
  enabled: boolean;
  loading: boolean;
  account: AccountPayload | null;
  members: AccountMember[];
  mode: AccountMode;
  login: LoginForm;
  register: RegisterForm;
  newTenantName: string;
  newMemberEmail: string;
  newMemberRole: string;
  busy: boolean;
  error: string | null;
  membersError: string | null;
  notice: string | null;
  onModeChange: (mode: AccountMode) => void;
  onLoginChange: (next: LoginForm) => void;
  onRegisterChange: (next: RegisterForm) => void;
  onLoginSubmit: (e: FormEvent) => void;
  onRegisterSubmit: (e: FormEvent) => void;
  onLogout: () => void;
  onSwitchTenant: (tenantId: string) => void;
  onNewTenantNameChange: (value: string) => void;
  onCreateTenant: (e: FormEvent) => void;
  onNewMemberEmailChange: (value: string) => void;
  onNewMemberRoleChange: (value: string) => void;
  onAddMember: (e: FormEvent) => void;
  onUpdateMemberRole: (userId: string, role: string) => void;
  onRemoveMember: (member: AccountMember) => void;
  onRefresh: () => void;
}

/**
 * Pure presentation for multi-tenant accounts: session sign-in/registration,
 * workspace switching, and role-aware member management. Testable via SSR.
 */
export function AccountPanelView({
  enabled,
  loading,
  account,
  members,
  mode,
  login,
  register,
  newTenantName,
  newMemberEmail,
  newMemberRole,
  busy,
  error,
  membersError,
  notice,
  onModeChange,
  onLoginChange,
  onRegisterChange,
  onLoginSubmit,
  onRegisterSubmit,
  onLogout,
  onSwitchTenant,
  onNewTenantNameChange,
  onCreateTenant,
  onNewMemberEmailChange,
  onNewMemberRoleChange,
  onAddMember,
  onUpdateMemberRole,
  onRemoveMember,
  onRefresh,
}: AccountViewProps) {
  if (!enabled) {
    return (
      <section className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Accounts unavailable</h2>
            <p className="panel-sub inline">
              Multi-tenant accounts and the assistant require a configured Postgres database.
            </p>
          </div>
        </div>
        <div className="alert warn">
          Accounts are disabled on this API — set <code>DATABASE_URL</code> and restart the Go API
          to enable sign-up, workspaces and role-based access.
        </div>
      </section>
    );
  }

  if (loading && !account) {
    return (
      <section className="panel">
        <div className="empty-state">
          <p className="empty-title">Checking your session…</p>
          <p>Looking for an existing workspace session cookie.</p>
        </div>
      </section>
    );
  }

  if (!account) {
    return (
      <div className="two-col">
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2 className="panel-title">
                {mode === "login" ? "Sign in" : "Create account"}
              </h2>
              <p className="panel-sub inline">
                {mode === "login"
                  ? "Use your email and password to open a workspace session."
                  : "Signing up creates a user and an owner workspace for you."}
              </p>
            </div>
          </div>
          {error ? <div className="alert error">{error}</div> : null}
          {notice ? <div className="alert ok">{notice}</div> : null}
          {mode === "login" ? (
            <form className="form stack" onSubmit={onLoginSubmit}>
              <label className="field">
                <span>Email</span>
                <input
                  type="email"
                  name="email"
                  autoComplete="username"
                  placeholder="you@example.com"
                  value={login.email}
                  onChange={(e) => onLoginChange({ ...login, email: e.target.value })}
                />
              </label>
              <label className="field">
                <span>Password</span>
                <input
                  type="password"
                  name="password"
                  autoComplete="current-password"
                  placeholder="••••••••"
                  value={login.password}
                  onChange={(e) => onLoginChange({ ...login, password: e.target.value })}
                />
              </label>
              <div className="row-actions">
                <button className="btn primary" type="submit" disabled={busy}>
                  {busy ? "Signing in…" : "Sign in"}
                </button>
                <button
                  className="btn ghost"
                  type="button"
                  disabled={busy}
                  onClick={() => onModeChange("register")}
                >
                  Create an account
                </button>
              </div>
              <p className="hint">
                Passwords are verified against PBKDF2 hashes; sessions use an HttpOnly,
                SameSite=Lax cookie.
              </p>
            </form>
          ) : (
            <form className="form stack" onSubmit={onRegisterSubmit}>
              <div className="field-row">
                <label className="field">
                  <span>Email</span>
                  <input
                    type="email"
                    name="email"
                    autoComplete="username"
                    placeholder="you@example.com"
                    value={register.email}
                    onChange={(e) => onRegisterChange({ ...register, email: e.target.value })}
                  />
                </label>
                <label className="field">
                  <span>Name</span>
                  <input
                    type="text"
                    name="name"
                    autoComplete="name"
                    placeholder="Your name"
                    value={register.name}
                    onChange={(e) => onRegisterChange({ ...register, name: e.target.value })}
                  />
                </label>
              </div>
              <label className="field">
                <span>Password (min 8 characters)</span>
                <input
                  type="password"
                  name="password"
                  autoComplete="new-password"
                  placeholder="Choose a strong password"
                  value={register.password}
                  onChange={(e) => onRegisterChange({ ...register, password: e.target.value })}
                />
              </label>
              <label className="field">
                <span>Workspace name (optional)</span>
                <input
                  type="text"
                  name="tenant_name"
                  placeholder="e.g. Research Desk"
                  value={register.tenant_name}
                  onChange={(e) => onRegisterChange({ ...register, tenant_name: e.target.value })}
                />
              </label>
              <div className="row-actions">
                <button className="btn primary" type="submit" disabled={busy}>
                  {busy ? "Creating account…" : "Create account"}
                </button>
                <button
                  className="btn ghost"
                  type="button"
                  disabled={busy}
                  onClick={() => onModeChange("login")}
                >
                  Have an account? Sign in
                </button>
              </div>
              <p className="hint">
                By creating an account you get an owner workspace. Invite teammates later from the
                Members panel once they have registered.
              </p>
            </form>
          )}
        </section>

        <section className="panel">
          <div className="panel-head">
            <div>
              <h2 className="panel-title">Multi-tenant workspaces</h2>
              <p className="panel-sub inline">
                Accounts and assistant data live in Postgres and are scoped by workspace.
              </p>
            </div>
          </div>
          <div className="stack">
            <p className="hint">
              <strong>Roles:</strong> owners and admins manage members; members can write research
              records, watchlists and chat conversations; viewers are read-only.
            </p>
            <p className="hint">
              <strong>Isolation:</strong> assistant conversations are tied to your user and active
              workspace, checked server-side on each request. Existing market data, journal and
              watchlists remain shared research data in this release.
            </p>
            <p className="hint">
              <strong>Sessions:</strong> sign-in sets an HttpOnly cookie and never stores your
              password in the browser. Use Sign out to revoke the session token.
            </p>
            <p className="hint">
              <strong>Assistant:</strong> once signed in, the Assistant tab adds a chat bot with
              optional voice input transcribed by the STT sidecar.
            </p>
          </div>
        </section>
      </div>
    );
  }

  const manageMembers = canManageMembers(account.role);
  const grantable = assignableRoles(account.role);
  const sortedMembers = [...members].sort((a, b) => a.email.localeCompare(b.email));

  return (
    <div className="two-col">
      <div className="stack">
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2 className="panel-title">Workspace</h2>
              <p className="panel-sub inline">
                Signed in as {account.user.name} · {account.user.email}
              </p>
            </div>
            <span className="pill">{roleLabel(account.role)}</span>
          </div>
          {error ? <div className="alert error">{error}</div> : null}
          {notice ? <div className="alert ok">{notice}</div> : null}
          <div className="journal-meta">
            <div className="journal-metric">
              <span className="journal-k">Current workspace</span>
              <span className="journal-v">{account.tenant.name}</span>
            </div>
            <div className="journal-metric">
              <span className="journal-k">Your workspaces</span>
              <span className="journal-v">{account.memberships.length}</span>
            </div>
            <div className="journal-metric">
              <span className="journal-k">Your role</span>
              <span className="journal-v">{roleLabel(account.role)}</span>
            </div>
          </div>
          <p className="hint">
            Workspace ID <code>{account.tenant.id}</code>
          </p>

          <h3 className="quality-h">Your workspaces</h3>
          <div className="stack">
            {account.memberships.length === 0 ? (
              <p className="empty-inline">No memberships reported.</p>
            ) : (
              account.memberships.map((m) => {
                const active = m.tenant_id === account.tenant.id;
                return (
                  <button
                    key={m.tenant_id}
                    type="button"
                    className={active ? "workspace-item active" : "workspace-item"}
                    disabled={busy || active}
                    onClick={() => onSwitchTenant(m.tenant_id)}
                  >
                    <span className="workspace-name">{m.tenant_name}</span>
                    <span className="workspace-meta">
                      {roleLabel(m.role)}
                      {active ? " · current" : " · switch"}
                    </span>
                  </button>
                );
              })
            )}
          </div>

          <form className="form stack" onSubmit={onCreateTenant}>
            <label className="field">
              <span>Create a new workspace</span>
              <input
                type="text"
                name="tenant_name"
                placeholder="e.g. Derivatives Desk"
                value={newTenantName}
                onChange={(e) => onNewTenantNameChange(e.target.value)}
              />
            </label>
            <div className="row-actions">
              <button className="btn primary small" type="submit" disabled={busy}>
                {busy ? "Working…" : "Create workspace"}
              </button>
              <button
                className="btn ghost small"
                type="button"
                disabled={busy}
                onClick={onLogout}
              >
                Sign out
              </button>
            </div>
            <p className="hint">
              Creating a workspace makes you its owner and switches your session to it.
            </p>
          </form>
        </section>
      </div>

      <div className="stack">
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2 className="panel-title">Members</h2>
              <p className="panel-sub inline">
                {sortedMembers.length === 1
                  ? `1 member in ${account.tenant.name}`
                  : `${sortedMembers.length} members in ${account.tenant.name}`}
              </p>
            </div>
            <button className="btn ghost small" type="button" disabled={busy} onClick={onRefresh}>
              Refresh
            </button>
          </div>
          {membersError ? <div className="alert error">{membersError}</div> : null}

          {manageMembers ? (
            <form className="form stack member-add" onSubmit={onAddMember}>
              <div className="field-row">
                <label className="field">
                  <span>Add member by email</span>
                  <input
                    type="email"
                    name="member_email"
                    placeholder="registered@example.com"
                    value={newMemberEmail}
                    onChange={(e) => onNewMemberEmailChange(e.target.value)}
                  />
                </label>
                <label className="field">
                  <span>Role</span>
                  <select
                    name="member_role"
                    value={newMemberRole}
                    onChange={(e) => onNewMemberRoleChange(e.target.value)}
                  >
                    {grantable.map((r) => (
                      <option key={r} value={r}>
                        {roleLabel(r)}
                      </option>
                    ))}
                  </select>
                </label>
              </div>
              <div className="row-actions">
                <button className="btn primary small" type="submit" disabled={busy}>
                  Add member
                </button>
              </div>
              <p className="hint">
                The person must already have an account. Owners can grant any role; admins can add
                members and viewers.
              </p>
            </form>
          ) : (
            <p className="hint">
              Signed in as {roleLabel(account.role)} — only owners and admins can manage members.
            </p>
          )}

          {sortedMembers.length === 0 ? (
            <p className="empty-inline">No members loaded.</p>
          ) : (
            <div className="table-wrap">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>Member</th>
                    <th>Role</th>
                    <th>Joined</th>
                    <th>Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {sortedMembers.map((m) => {
                    const isSelf = m.user_id === account.user.id;
                    const canTouch =
                      manageMembers && !isSelf && canManageMember(account.role, m.role);
                    return (
                      <tr key={m.user_id}>
                        <td>
                          <div className="strong">
                            {m.name || m.email}
                            {isSelf ? <span className="muted"> (you)</span> : null}
                          </div>
                          <div className="muted">{m.email}</div>
                        </td>
                        <td>
                          {canTouch ? (
                            <select
                              aria-label={`Role for ${m.email}`}
                              value={m.role}
                              disabled={busy}
                              onChange={(e) => onUpdateMemberRole(m.user_id, e.target.value)}
                            >
                              {grantable.map((r) => (
                                <option key={r} value={r}>
                                  {roleLabel(r)}
                                </option>
                              ))}
                            </select>
                          ) : (
                            <span className="pill">{roleLabel(m.role)}</span>
                          )}
                        </td>
                        <td>{fmtDateTime(m.joined_at)}</td>
                        <td>
                          {canTouch ? (
                            <button
                              className="btn ghost small"
                              type="button"
                              disabled={busy}
                              onClick={() => onRemoveMember(m)}
                            >
                              Remove
                            </button>
                          ) : (
                            <span className="muted">—</span>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
          <p className="hint">
            Server-side guards block removing or demoting the last owner and enforce role limits
            on every request.
          </p>
        </section>
      </div>
    </div>
  );
}

export interface AccountPanelProps {
  enabled: boolean;
  onAccountChange?: (account: AccountPayload | null) => void;
}

export function AccountPanel({ enabled, onAccountChange }: AccountPanelProps) {
  const [account, setAccount] = useState<AccountPayload | null>(null);
  const [members, setMembers] = useState<AccountMember[]>([]);
  const [loading, setLoading] = useState(enabled);
  const [mode, setMode] = useState<AccountMode>("login");
  const [login, setLogin] = useState<LoginForm>(EMPTY_LOGIN);
  const [register, setRegister] = useState<RegisterForm>(EMPTY_REGISTER);
  const [newTenantName, setNewTenantName] = useState("");
  const [newMemberEmail, setNewMemberEmail] = useState("");
  const [newMemberRole, setNewMemberRole] = useState("member");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [membersError, setMembersError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const publish = useCallback(
    (next: AccountPayload | null) => {
      setAccount(next);
      onAccountChange?.(next);
    },
    [onAccountChange],
  );

  const loadMembers = useCallback(async (active: AccountPayload | null) => {
    if (!active) {
      setMembers([]);
      return;
    }
    try {
      setMembers(await api.listMembers());
      setMembersError(null);
    } catch (err) {
      const msg = errorMessage(err);
      if (isSignedOutMessage(msg)) {
        publish(null);
        setMembers([]);
      } else {
        setMembersError(msg);
      }
    }
  }, [publish]);

  useEffect(() => {
    if (!enabled) {
      setLoading(false);
      return;
    }
    let cancelled = false;
    setLoading(true);
    void api
      .accountMe()
      .then((ac) => {
        if (cancelled) return;
        setAccount(ac);
        onAccountChange?.(ac);
        void loadMembers(ac);
      })
      .catch((err) => {
        if (cancelled) return;
        const msg = errorMessage(err);
        setAccount(null);
        onAccountChange?.(null);
        if (!isSignedOutMessage(msg)) setError(msg);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [enabled, onAccountChange, loadMembers]);

  function switchMode(next: AccountMode) {
    setMode(next);
    setError(null);
    setNotice(null);
  }

  async function handleLogin(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setNotice(null);
    if (!login.email.trim() || !login.password) {
      setError("Email and password are required.");
      return;
    }
    setBusy(true);
    try {
      const ac = await api.accountLogin({
        email: login.email.trim(),
        password: login.password,
      });
      publish(ac);
      setLogin(EMPTY_LOGIN);
      setNotice(`Signed in as ${ac.user.email}.`);
      void loadMembers(ac);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleRegister(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setNotice(null);
    if (!register.email.trim() || !register.name.trim() || !register.password) {
      setError("Email, name and password are required.");
      return;
    }
    setBusy(true);
    try {
      const ac = await api.accountRegister({
        email: register.email.trim(),
        name: register.name.trim(),
        password: register.password,
        tenant_name: register.tenant_name.trim(),
      });
      publish(ac);
      setRegister(EMPTY_REGISTER);
      setNotice(`Created workspace ${ac.tenant.name}.`);
      void loadMembers(ac);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleLogout() {
    setError(null);
    setNotice(null);
    setBusy(true);
    try {
      await api.accountLogout();
      publish(null);
      setMembers([]);
      setMembersError(null);
      setNotice("Signed out.");
    } catch (err) {
      const msg = errorMessage(err);
      if (isSignedOutMessage(msg)) {
        publish(null);
        setMembers([]);
        setNotice("Signed out.");
      } else {
        setError(msg);
      }
    } finally {
      setBusy(false);
    }
  }

  async function handleSwitchTenant(tenantId: string) {
    setError(null);
    setNotice(null);
    setBusy(true);
    try {
      const ac = await api.switchTenant(tenantId);
      publish(ac);
      setNewMemberEmail("");
      setNotice(`Switched to ${ac.tenant.name}.`);
      await loadMembers(ac);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleCreateTenant(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setNotice(null);
    const name = newTenantName.trim();
    if (!name) {
      setError("Workspace name is required.");
      return;
    }
    setBusy(true);
    try {
      const ac = await api.createTenant(name);
      publish(ac);
      setNewTenantName("");
      setNewMemberEmail("");
      setNotice(`Created workspace ${ac.tenant.name}.`);
      await loadMembers(ac);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleAddMember(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setMembersError(null);
    setNotice(null);
    const email = newMemberEmail.trim();
    if (!email) {
      setMembersError("Member email is required.");
      return;
    }
    setBusy(true);
    try {
      const member = await api.addMember(email, newMemberRole);
      setNewMemberEmail("");
      setNotice(`Added ${member.email} as ${roleLabel(member.role)}.`);
      await loadMembers(account);
    } catch (err) {
      setMembersError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleUpdateMemberRole(userId: string, role: string) {
    setError(null);
    setMembersError(null);
    setNotice(null);
    setBusy(true);
    try {
      const updated = await api.updateMemberRole(userId, role);
      setMembers((cur) => cur.map((m) => (m.user_id === updated.user_id ? updated : m)));
      setNotice(`Updated ${updated.email} to ${roleLabel(updated.role)}.`);
      if (account && userId === account.user.id) {
        try {
          const fresh = await api.accountMe();
          publish(fresh);
        } catch (err) {
          if (isSignedOutMessage(errorMessage(err))) publish(null);
        }
      }
    } catch (err) {
      setMembersError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleRemoveMember(member: AccountMember) {
    if (!window.confirm(`Remove ${member.email} from ${account?.tenant.name ?? "this workspace"}?`)) {
      return;
    }
    setError(null);
    setMembersError(null);
    setNotice(null);
    setBusy(true);
    try {
      await api.removeMember(member.user_id);
      setMembers((cur) => cur.filter((m) => m.user_id !== member.user_id));
      setNotice(`Removed ${member.email}.`);
    } catch (err) {
      setMembersError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <AccountPanelView
      enabled={enabled}
      loading={loading}
      account={account}
      members={members}
      mode={mode}
      login={login}
      register={register}
      newTenantName={newTenantName}
      newMemberEmail={newMemberEmail}
      newMemberRole={newMemberRole}
      busy={busy}
      error={error}
      membersError={membersError}
      notice={notice}
      onModeChange={switchMode}
      onLoginChange={setLogin}
      onRegisterChange={setRegister}
      onLoginSubmit={(e) => void handleLogin(e)}
      onRegisterSubmit={(e) => void handleRegister(e)}
      onLogout={() => void handleLogout()}
      onSwitchTenant={(id) => void handleSwitchTenant(id)}
      onNewTenantNameChange={setNewTenantName}
      onCreateTenant={(e) => void handleCreateTenant(e)}
      onNewMemberEmailChange={setNewMemberEmail}
      onNewMemberRoleChange={setNewMemberRole}
      onAddMember={(e) => void handleAddMember(e)}
      onUpdateMemberRole={(userId, role) => void handleUpdateMemberRole(userId, role)}
      onRemoveMember={(m) => void handleRemoveMember(m)}
      onRefresh={() => void loadMembers(account)}
    />
  );
}
