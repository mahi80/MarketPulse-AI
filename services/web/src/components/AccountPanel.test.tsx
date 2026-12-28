import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import {
  AccountPanelView,
  assignableRoles,
  canManageMember,
  canManageMembers,
  isSignedOutMessage,
  roleLabel,
  type AccountViewProps,
} from "./AccountPanel";
import type { AccountMember, AccountPayload } from "../types";

const account = (over: Partial<AccountPayload> = {}): AccountPayload => ({
  user: {
    id: "usr-1",
    email: "owner@example.com",
    name: "Asha Owner",
    created_at: "2026-12-28T09:00:00Z",
  },
  tenant: {
    id: "tnt-1",
    name: "Research Desk",
    created_at: "2026-12-28T09:00:00Z",
  },
  role: "owner",
  memberships: [
    {
      tenant_id: "tnt-1",
      tenant_name: "Research Desk",
      role: "owner",
      joined_at: "2026-12-28T09:00:00Z",
    },
    {
      tenant_id: "tnt-2",
      tenant_name: "Derivatives Desk",
      role: "admin",
      joined_at: "2026-12-28T09:05:00Z",
    },
  ],
  ...over,
});

const members: AccountMember[] = [
  {
    user_id: "usr-1",
    email: "owner@example.com",
    name: "Asha Owner",
    role: "owner",
    joined_at: "2026-12-28T09:00:00Z",
  },
  {
    user_id: "usr-2",
    email: "bob@example.com",
    name: "Bob Admin",
    role: "admin",
    joined_at: "2026-12-28T09:10:00Z",
  },
  {
    user_id: "usr-3",
    email: "carol@example.com",
    name: "Carol Member",
    role: "member",
    joined_at: "2026-12-28T09:20:00Z",
  },
  {
    user_id: "usr-4",
    email: "dave@example.com",
    name: "Dave Viewer",
    role: "viewer",
    joined_at: "2026-12-28T09:30:00Z",
  },
];

function baseProps(over: Partial<AccountViewProps> = {}): AccountViewProps {
  return {
    enabled: true,
    loading: false,
    account: null,
    members: [],
    mode: "login",
    login: { email: "", password: "" },
    register: { email: "", name: "", password: "", tenant_name: "" },
    newTenantName: "",
    newMemberEmail: "",
    newMemberRole: "member",
    busy: false,
    error: null,
    membersError: null,
    notice: null,
    onModeChange: () => {},
    onLoginChange: () => {},
    onRegisterChange: () => {},
    onLoginSubmit: () => {},
    onRegisterSubmit: () => {},
    onLogout: () => {},
    onSwitchTenant: () => {},
    onNewTenantNameChange: () => {},
    onCreateTenant: () => {},
    onNewMemberEmailChange: () => {},
    onNewMemberRoleChange: () => {},
    onAddMember: () => {},
    onUpdateMemberRole: () => {},
    onRemoveMember: () => {},
    onRefresh: () => {},
    ...over,
  };
}

describe("account helpers", () => {
  it("labels roles and applies management rules", () => {
    expect(roleLabel("owner")).toBe("Owner");
    expect(roleLabel("admin")).toBe("Admin");
    expect(roleLabel("member")).toBe("Member");
    expect(roleLabel("viewer")).toBe("Viewer");
    expect(roleLabel("custom")).toBe("custom");

    expect(canManageMembers("owner")).toBe(true);
    expect(canManageMembers("admin")).toBe(true);
    expect(canManageMembers("member")).toBe(false);
    expect(canManageMembers("viewer")).toBe(false);

    expect(assignableRoles("owner")).toEqual(["owner", "admin", "member", "viewer"]);
    expect(assignableRoles("admin")).toEqual(["member", "viewer"]);
    expect(assignableRoles("member")).toEqual([]);
    expect(assignableRoles("viewer")).toEqual([]);

    expect(canManageMember("owner", "owner")).toBe(true);
    expect(canManageMember("owner", "viewer")).toBe(true);
    expect(canManageMember("admin", "member")).toBe(true);
    expect(canManageMember("admin", "viewer")).toBe(true);
    expect(canManageMember("admin", "admin")).toBe(false);
    expect(canManageMember("admin", "owner")).toBe(false);
    expect(canManageMember("member", "viewer")).toBe(false);
  });

  it("recognises signed-out API errors", () => {
    expect(isSignedOutMessage("login required")).toBe(true);
    expect(isSignedOutMessage("invalid session")).toBe(true);
    expect(isSignedOutMessage("missing API key")).toBe(true);
    expect(isSignedOutMessage("invalid API key")).toBe(true);
    expect(isSignedOutMessage("accounts unavailable: DATABASE_URL not configured")).toBe(false);
  });
});

describe("AccountPanelView", () => {
  it("renders the disabled state when accounts are not configured", () => {
    const html = renderToStaticMarkup(<AccountPanelView {...baseProps({ enabled: false })} />);
    expect(html).toContain("Accounts unavailable");
    expect(html).toContain("DATABASE_URL");
  });

  it("renders a session check and the sign-in form when signed out", () => {
    const loading = renderToStaticMarkup(
      <AccountPanelView {...baseProps({ loading: true })} />,
    );
    expect(loading).toContain("Checking your session");

    const html = renderToStaticMarkup(<AccountPanelView {...baseProps()} />);
    expect(html).toContain("Sign in");
    expect(html).toContain("Create an account");
    expect(html).toContain('name="email"');
    expect(html).toContain('name="password"');
    expect(html).toContain("Multi-tenant workspaces");
    expect(html).toContain("HttpOnly");
  });

  it("renders the registration form with workspace name", () => {
    const html = renderToStaticMarkup(
      <AccountPanelView {...baseProps({ mode: "register" })} />,
    );
    expect(html).toContain("Create account");
    expect(html).toContain("Workspace name (optional)");
    expect(html).toContain('name="tenant_name"');
    expect(html).toContain("Have an account? Sign in");
  });

  it("surfaces auth errors and notices", () => {
    const html = renderToStaticMarkup(
      <AccountPanelView
        {...baseProps({ error: "invalid email or password", notice: "Signed out." })}
      />,
    );
    expect(html).toContain("invalid email or password");
    expect(html).toContain("Signed out.");
  });

  it("renders signed-in owner workspace switching and member management", () => {
    const html = renderToStaticMarkup(
      <AccountPanelView
        {...baseProps({
          account: account(),
          members,
          newMemberEmail: "new@example.com",
          newMemberRole: "admin",
        })}
      />,
    );
    expect(html).toContain("Research Desk");
    expect(html).toContain("Derivatives Desk");
    expect(html).toContain("Signed in as Asha Owner");
    expect(html).toContain("owner@example.com");
    expect(html).toContain("· current");
    expect(html).toContain("· switch");
    expect(html).toContain("Create a new workspace");
    expect(html).toContain("Create workspace");
    expect(html).toContain("Sign out");
    expect(html).toContain("4 members in Research Desk");
    expect(html).toContain("Add member by email");
    expect(html).toContain('value="new@example.com"');
    // Owner add-role select offers every role.
    expect(html).toContain('<option value="owner">Owner</option>');
    expect(html).toContain('<option value="admin">Admin</option>');
    expect(html).toContain("bob@example.com");
    expect(html).toContain("carol@example.com");
    expect(html).toContain("dave@example.com");
    // Other members get a role select and a remove action; self is marked and static.
    expect(html).toContain('aria-label="Role for bob@example.com"');
    expect(html).toContain('aria-label="Role for carol@example.com"');
    expect(html).toContain("(you)");
    expect(html).toContain("Remove");
  });

  it("limits admin grants to member/viewer and hides protected rows", () => {
    const adminAccount = account({
      role: "admin",
      user: {
        id: "usr-2",
        email: "bob@example.com",
        name: "Bob Admin",
        created_at: "2026-12-28T09:10:00Z",
      },
    });
    const html = renderToStaticMarkup(
      <AccountPanelView {...baseProps({ account: adminAccount, members })} />,
    );
    expect(html).toContain("Add member by email");
    expect(html).not.toContain('<option value="owner">Owner</option>');
    // The owner row is not editable by an admin; the member row is.
    expect(html).not.toContain('aria-label="Role for owner@example.com"');
    expect(html).toContain('aria-label="Role for carol@example.com"');
    expect(html).toContain("admins can add");
  });

  it("renders a read-only member list for viewers", () => {
    const viewerAccount = account({
      role: "viewer",
      user: {
        id: "usr-4",
        email: "dave@example.com",
        name: "Dave Viewer",
        created_at: "2026-12-28T09:30:00Z",
      },
    });
    const html = renderToStaticMarkup(
      <AccountPanelView {...baseProps({ account: viewerAccount, members })} />,
    );
    expect(html).toContain("Signed in as Viewer");
    expect(html).not.toContain("Add member by email");
    expect(html).not.toContain("Remove");
    expect(html).not.toContain("aria-label=");
    expect(html).toContain("only owners and admins can manage members");
  });

  it("shows empty members, list errors and workspace status", () => {
    const html = renderToStaticMarkup(
      <AccountPanelView
        {...baseProps({
          account: account({ role: "member" }),
          members: [],
          membersError: "failed to load members",
          error: "cannot demote the last owner",
          notice: "Created workspace X.",
        })}
      />,
    );
    expect(html).toContain("No members loaded.");
    expect(html).toContain("failed to load members");
    expect(html).toContain("cannot demote the last owner");
    expect(html).toContain("Created workspace X.");
  });
});
