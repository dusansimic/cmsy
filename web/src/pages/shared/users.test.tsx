import { Code } from "@connectrpc/connect";
import { expect, test, vi } from "vitest";
import { userEvent } from "vitest/browser";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { Role, UserStatus } from "@/gen/cmsy/v1/types_pb";
import { anna, boris, loginPage, reasonError, scopeOf, wanda } from "@/test/fixtures";
import { renderApp } from "@/test/render";

type Services = NonNullable<Parameters<typeof renderApp>[0]>;

const tenantAdmin: Services = {
  path: "/t/bakery/users",
  auth: { getLoginPage: () => loginPage("bakery") },
  profile: { getMe: () => ({ user: anna, tenant: { slug: "bakery", name: "The Bakery" } }) },
};

function open(users: Services["users"], options: Services = tenantAdmin) {
  return renderApp({
    ...options,
    users: {
      listUsers: () => ({ users: [boris, wanda] }),
      listInvites: () => ({}),
      ...users,
    },
  });
}

test("shows waiting users first and approves one as writer", async () => {
  const approveUser = vi.fn<(...args: unknown[]) => void>();
  const screen = await open({
    approveUser: (request, context) => {
      approveUser(request.userId, request.role, scopeOf(context));
      return { user: { ...wanda, status: UserStatus.ACTIVE } };
    },
  });
  const table = screen.getByRole("table", { name: "Users" });
  await expect.element(table).toBeVisible();
  const rows = table.getByRole("row").elements();
  expect(rows[1]?.textContent).toContain("Wanda");
  expect(rows[2]?.textContent).toContain("Boris");

  await screen.getByRole("button", { name: "Approve Wanda" }).click();
  const dialog = screen.getByRole("dialog", { name: "Approve Wanda?" });
  await expect.element(dialog.getByLabelText("Role")).toHaveValue(String(Role.WRITER));
  await dialog.getByRole("button", { name: "Approve" }).click();

  await expect.element(screen.getByText("Wanda is approved.")).toBeVisible();
  await expect.element(dialog).not.toBeInTheDocument();
  expect(approveUser).toHaveBeenCalledExactlyOnceWith(wanda.id, Role.WRITER, {
    actor: null,
    tenant: "bakery",
  });
});

test("asks before it disables a user, and keeps the focus", async () => {
  const disableUser = vi.fn<(...args: unknown[]) => void>();
  const screen = await open({
    disableUser: (request) => {
      disableUser(request.userId);
      return { user: boris };
    },
  });
  const actions = screen.getByRole("button", { name: "Actions for Boris" });

  await actions.click();
  await screen.getByRole("menuitem", { name: "Disable" }).click();
  const dialog = screen.getByRole("alertdialog", { name: "Disable Boris?" });
  await expect.element(dialog).toBeVisible();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  expect(disableUser).not.toHaveBeenCalled();
  await expect.element(actions).toHaveFocus();

  await actions.click();
  await screen.getByRole("menuitem", { name: "Disable" }).click();
  await dialog.getByRole("button", { name: "Disable" }).click();

  await expect.element(screen.getByText("Boris is disabled.")).toBeVisible();
  expect(disableUser).toHaveBeenCalledExactlyOnceWith(boris.id);
});

test("shows the error of a refused change in the dialog", async () => {
  const screen = await open({
    changeUserRole: () => {
      throw reasonError(ErrorReason.LAST_ADMIN);
    },
  });

  await screen.getByRole("button", { name: "Actions for Boris" }).click();
  await screen.getByRole("menuitem", { name: "Change role" }).click();
  const dialog = screen.getByRole("dialog", { name: "Change the role of Boris" });
  await dialog.getByLabelText("Role").selectOptions("Editor");
  await dialog.getByRole("button", { name: "Change role" }).click();

  await expect
    .element(dialog.getByRole("alert"))
    .toMatchTextContent("This is the last active administrator.");
});

test("invites a user and shows the link one time", async () => {
  const inviteUser = vi.fn<(...args: unknown[]) => void>();
  const screen = await open({
    inviteUser: (request) => {
      if (request.email === "boris@example.com") {
        throw reasonError(ErrorReason.EMAIL_TAKEN, Code.AlreadyExists);
      }
      inviteUser(request.email, request.name, request.role);
      return { invite: { email: request.email }, link: "https://cms.example/t/bakery/invite#abc" };
    },
  });
  await screen.getByRole("button", { name: "Invite user" }).click();
  const dialog = screen.getByRole("dialog", { name: "Invite a user" });
  const email = dialog.getByLabelText("Email");

  await email.fill("not an address");
  await dialog.getByRole("button", { name: "Create invite" }).click();
  await expect.element(email).toHaveAccessibleDescription("Enter a valid email address.");

  await email.fill("boris@example.com");
  await dialog.getByRole("button", { name: "Create invite" }).click();
  await expect.element(email).toHaveAccessibleDescription("A user with this email exists already.");
  await expect.element(email).toHaveFocus();

  await email.fill("nina@example.com");
  await dialog.getByRole("button", { name: "Create invite" }).click();

  const ready = screen.getByRole("dialog", { name: "Invite for nina@example.com" });
  await expect
    .element(ready.getByLabelText("Invite link"))
    .toHaveValue("https://cms.example/t/bakery/invite#abc");
  expect(inviteUser).toHaveBeenCalledExactlyOnceWith("nina@example.com", "", Role.WRITER);

  await ready.getByRole("button", { name: "Done" }).click();
  await expect.element(screen.getByRole("button", { name: "Invite user" })).toHaveFocus();
  // The link is gone for ever.
  await screen.getByRole("button", { name: "Invite user" }).click();
  await expect.element(dialog.getByLabelText("Email")).toHaveValue("");
});

test("revokes an invite", async () => {
  const revokeInvite = vi.fn<(...args: unknown[]) => void>();
  let invites = [{ id: "i1", email: "nina@example.com", role: Role.EDITOR }];
  const screen = await open({
    listInvites: () => ({ invites }),
    revokeInvite: (request) => {
      revokeInvite(request.inviteId);
      invites = [];
      return {};
    },
  });

  await screen.getByRole("button", { name: "Revoke the invite for nina@example.com" }).click();
  await screen.getByRole("alertdialog").getByRole("button", { name: "Revoke" }).click();

  await expect.element(screen.getByText("No open invites.")).toBeVisible();
  await expect.element(screen.getByRole("heading", { name: "Open invites" })).toHaveFocus();
  expect(revokeInvite).toHaveBeenCalledExactlyOnceWith("i1");
});

test("keeps the focus in the page after a rejection", async () => {
  let rejected = false;
  const screen = await open({
    listUsers: () => ({ users: rejected ? [boris] : [wanda, boris] }),
    rejectUser: () => {
      rejected = true;
      return {};
    },
  });

  await screen.getByRole("button", { name: "Reject Wanda" }).click();
  await screen.getByRole("alertdialog").getByRole("button", { name: "Reject" }).click();

  await expect.element(screen.getByText("Wanda is rejected.")).toBeVisible();
  await expect
    .poll(() => screen.getByRole("main").element().contains(document.activeElement))
    .toBe(true);
});

test("makes a password reset link and ends sessions", async () => {
  const endUserSession = vi.fn<(...args: unknown[]) => void>();
  let sessions = [{ id: "s1", userAgent: "Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0" }];
  const screen = await open({
    createPasswordReset: () => ({ link: "https://cms.example/t/bakery/reset#xyz" }),
    listUserSessions: () => ({ sessions }),
    endUserSession: (request) => {
      endUserSession(request.userId, request.sessionId);
      sessions = [];
      return {};
    },
  });

  await screen.getByRole("button", { name: "Actions for Boris" }).click();
  await screen.getByRole("menuitem", { name: "Password reset link" }).click();
  await screen.getByRole("button", { name: "Create link" }).click();
  await expect
    .element(screen.getByLabelText("Reset link"))
    .toHaveValue("https://cms.example/t/bakery/reset#xyz");
  await screen.getByRole("button", { name: "Done" }).click();

  await screen.getByRole("button", { name: "Actions for Boris" }).click();
  await screen.getByRole("menuitem", { name: "Sessions" }).click();
  await screen.getByRole("button", { name: "End the session of Firefox on Linux" }).click();
  await screen
    .getByRole("alertdialog", { name: "End this session?" })
    .getByRole("button", { name: "End" })
    .click();

  await expect.element(screen.getByText("The session is ended.")).toBeVisible();
  expect(endUserSession).toHaveBeenCalledExactlyOnceWith(boris.id, "s1");
  // The focus stays in the dialog, not on the body of the page.
  await expect.element(screen.getByText("No active sessions.")).toBeVisible();
  await expect
    .poll(() => screen.getByRole("dialog").element().contains(document.activeElement))
    .toBe(true);
});

test("filters by status", async () => {
  const listUsers = vi.fn<(...args: unknown[]) => void>();
  const screen = await open({
    listUsers: (request) => {
      listUsers(request.status);
      return { users: request.status === UserStatus.DISABLED ? [] : [boris] };
    },
  });

  await screen.getByLabelText("Show").selectOptions("Disabled");

  await expect.element(screen.getByText("No user has this status.")).toBeVisible();
  expect(listUsers).toHaveBeenLastCalledWith(UserStatus.DISABLED);
});

test("sends both headers when the deployment administrator works on a tenant", async () => {
  const listUsers = vi.fn<(...args: unknown[]) => void>();
  const enableUser = vi.fn<(...args: unknown[]) => void>();
  const listTenants = vi.fn<(...args: unknown[]) => void>();
  const screen = await open(
    {
      listUsers: (_, context) => {
        listUsers(scopeOf(context));
        return { users: [{ ...boris, status: UserStatus.DISABLED }] };
      },
      enableUser: (_, context) => {
        enableUser(scopeOf(context));
        return {};
      },
    },
    {
      path: "/admin/tenants/bakery/users",
      profile: { getMe: () => ({ user: { ...anna, role: Role.DEPLOYMENT_ADMIN } }) },
      tenants: {
        listTenants: (_, context) => {
          listTenants(scopeOf(context));
          return { tenants: [{ id: "t1", slug: "bakery", name: "The Bakery", online: true }] };
        },
      },
    },
  );

  await screen.getByRole("button", { name: "Actions for Boris" }).click();
  await screen.getByRole("menuitem", { name: "Enable" }).click();

  await expect.element(screen.getByText("Boris is enabled.")).toBeVisible();
  const both = { actor: "deployment", tenant: "bakery" };
  expect(listUsers).toHaveBeenCalledWith(both);
  expect(enableUser).toHaveBeenCalledExactlyOnceWith(both);
  expect(listTenants).toHaveBeenCalledWith({ actor: "deployment", tenant: null });
});

test("warns before it approves a user with an unverified email", async () => {
  const screen = await open({
    listUsers: () => ({ users: [{ ...wanda, emailUnverified: true }] }),
  });

  await expect.element(screen.getByText("Email not verified")).toBeVisible();
  await screen.getByRole("button", { name: "Approve Wanda" }).click();
  await expect
    .element(screen.getByRole("dialog", { name: "Approve Wanda?" }))
    .toMatchTextContent("The provider did not verify wanda@example.com.");
});

test("offers no reset link for the own account", async () => {
  const screen = await open({ listUsers: () => ({ users: [anna, boris] }) });

  await screen.getByRole("button", { name: "Actions for Boris" }).click();
  await expect.element(screen.getByRole("menuitem", { name: "Password reset link" })).toBeVisible();
  await userEvent.keyboard("{Escape}");
  await expect.element(screen.getByRole("menu")).not.toBeInTheDocument();

  await screen.getByRole("button", { name: "Actions for Anna" }).click();
  await expect.element(screen.getByRole("menuitem", { name: "Change role" })).toBeVisible();
  await expect
    .element(screen.getByRole("menuitem", { name: "Password reset link" }))
    .not.toBeInTheDocument();
});
