import { Code } from "@connectrpc/connect";
import { expect, test, vi } from "vitest";
import { ActorKind } from "@/gen/cmsy/v1/audit_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { browser } from "@/lib/browser";
import { anna, loginPage, reasonError } from "@/test/fixtures";
import { renderApp } from "@/test/render";

const tenant = { slug: "bakery", name: "The Bakery" };
const auth = { getLoginPage: () => loginPage("bakery") };
const sessions = [
  { id: "s1", userAgent: "Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0", current: true },
  { id: "s2", userAgent: "Mozilla/5.0 (Windows NT 10.0) Chrome/140 Safari/537.36" },
];

test("changes the password and shows a wrong one at its field", async () => {
  const changePassword = vi.fn<(...args: unknown[]) => void>();
  const screen = await renderApp({
    path: "/t/bakery/profile",
    auth,
    profile: {
      getMe: () => ({ user: anna, tenant }),
      listMySessions: () => ({ sessions }),
      changePassword: (request) => {
        if (request.currentPassword === "wrong") {
          throw reasonError(ErrorReason.WRONG_PASSWORD, Code.InvalidArgument);
        }
        changePassword(request.currentPassword, request.newPassword);
        return {};
      },
    },
  });
  const current = screen.getByLabelText("Current password");
  const next = screen.getByLabelText("New password");
  await expect.element(current).toHaveAttribute("autocomplete", "current-password");
  await expect.element(next).toHaveAttribute("autocomplete", "new-password");

  await current.fill("wrong");
  await next.fill("another long password");
  await screen.getByRole("button", { name: "Change password" }).click();
  await expect.element(current).toHaveAccessibleDescription("The current password is wrong.");
  await expect.element(current).toHaveFocus();

  await current.fill("the old password");
  await screen.getByRole("button", { name: "Change password" }).click();

  await expect.element(screen.getByText("The password is changed.")).toBeVisible();
  await expect.element(current).toHaveValue("");
  await expect.element(next).toHaveValue("");
  expect(changePassword).toHaveBeenCalledExactlyOnceWith(
    "the old password",
    "another long password",
  );
});

test("marks this device and ends the other sessions", async () => {
  const endOthers = vi.fn<(...args: unknown[]) => void>();
  let list = sessions;
  const screen = await renderApp({
    path: "/t/bakery/profile",
    auth,
    profile: {
      getMe: () => ({ user: anna, tenant }),
      listMySessions: () => ({ sessions: list }),
      endMyOtherSessions: () => {
        endOthers();
        list = sessions.slice(0, 1);
        return {};
      },
    },
  });

  await expect.element(screen.getByText("This device")).toBeVisible();
  await screen.getByRole("button", { name: "End all other sessions" }).click();
  await screen
    .getByRole("alertdialog")
    .getByRole("button", { name: "End all other sessions" })
    .click();

  await expect.element(screen.getByText("Chrome on Windows")).not.toBeInTheDocument();
  expect(endOthers).toHaveBeenCalledTimes(1);
  // The button is gone, so the focus goes into the content.
  await expect
    .poll(() => screen.getByRole("main").element().contains(document.activeElement))
    .toBe(true);
});

test("signs out when the session of this device ends", async () => {
  const endMySession = vi.fn<(...args: unknown[]) => void>();
  const screen = await renderApp({
    path: "/t/bakery/profile",
    auth,
    profile: {
      getMe: () => ({ user: anna, tenant }),
      listMySessions: () => ({ sessions }),
      endMySession: (request) => {
        endMySession(request.sessionId);
        return {};
      },
    },
  });

  await screen.getByRole("button", { name: "End the session of Firefox on Linux" }).click();
  await screen.getByRole("alertdialog").getByRole("button", { name: "End" }).click();

  await expect
    .element(screen.getByRole("heading", { name: "Sign in to The Bakery" }))
    .toBeVisible();
  expect(endMySession).toHaveBeenCalledExactlyOnceWith("s1");
});

test("asks for the password before it connects the provider", async () => {
  const assign = vi.spyOn(browser, "assign").mockImplementation(() => {});
  const startProviderLink = vi.fn<(password: string) => void>();
  const screen = await renderApp({
    path: "/t/bakery/profile?error=email_not_verified",
    auth: { getLoginPage: () => loginPage("bakery", "Company login") },
    profile: {
      getMe: () => ({ user: anna, tenant }),
      listMySessions: () => ({}),
      startProviderLink: ({ currentPassword }) => {
        startProviderLink(currentPassword);
        if (currentPassword === "wrong") {
          throw reasonError(ErrorReason.WRONG_PASSWORD, Code.InvalidArgument);
        }
        return { url: "https://id.example.com/authorize" };
      },
    },
  });

  await expect
    .element(screen.getByRole("alert"))
    .toHaveTextContent("The provider did not verify your email address.");
  await screen.getByRole("button", { name: "Connect Company login" }).click();
  const dialog = screen.getByRole("dialog");
  const password = dialog.getByLabelText("Current password");
  await expect.element(password).toHaveAttribute("autocomplete", "current-password");

  await dialog.getByRole("button", { name: "Continue" }).click();
  await expect.element(password).toHaveAccessibleDescription("Enter a value.");
  expect(startProviderLink).not.toHaveBeenCalled();

  await password.fill("wrong");
  await dialog.getByRole("button", { name: "Continue" }).click();
  await expect.element(password).toHaveAccessibleDescription("The current password is wrong.");
  expect(assign).not.toHaveBeenCalled();

  await password.fill("the old password");
  await dialog.getByRole("button", { name: "Continue" }).click();

  await expect.poll(() => assign.mock.calls).toEqual([["https://id.example.com/authorize"]]);
  expect(startProviderLink.mock.calls).toEqual([["wrong"], ["the old password"]]);
});

test("does not connect an account without a password", async () => {
  const screen = await renderApp({
    path: "/t/bakery/profile",
    auth: { getLoginPage: () => loginPage("bakery", "Company login") },
    profile: {
      getMe: () => ({ user: { ...anna, hasPassword: false }, tenant }),
      listMySessions: () => ({}),
    },
  });

  await expect
    .element(screen.getByRole("button", { name: "Connect Company login" }))
    .toBeDisabled();
});

test("does not disconnect an account without a password", async () => {
  const screen = await renderApp({
    path: "/t/bakery/profile?linked=1",
    auth: { getLoginPage: () => loginPage("bakery", "Company login") },
    profile: {
      getMe: () => ({ user: { ...anna, hasPassword: false }, tenant, providerLinked: true }),
      listMySessions: () => ({}),
    },
  });

  await expect.element(screen.getByText("The provider is connected.")).toBeVisible();
  await expect.element(screen.getByRole("button", { name: "Disconnect provider" })).toBeDisabled();
  await expect.element(screen.getByLabelText("Current password")).not.toBeInTheDocument();
});

test("shows the audit log as sentences and loads more", async () => {
  const screen = await renderApp({
    path: "/t/bakery/audit",
    auth,
    profile: { getMe: () => ({ user: anna, tenant }) },
    audit: {
      listAuditEvents: ({ pageToken }) =>
        pageToken
          ? {
              events: [
                { id: "1", action: "tenant.created", details: { name: "B", slug: "bakery" } },
              ],
            }
          : {
              events: [
                {
                  id: "3",
                  action: "user.role_changed",
                  actorKind: ActorKind.USER,
                  actorName: "Anna",
                  details: { email: "boris@example.com", role: "editor", old_role: "writer" },
                },
                {
                  id: "2",
                  action: "something.new",
                  actorKind: ActorKind.DEPLOYMENT_ADMIN,
                  actorName: "Root",
                },
              ],
              nextPageToken: "2",
            },
    },
  });

  await expect
    .element(screen.getByRole("listitem").filter({ hasText: "Anna changed the role" }))
    .toHaveTextContent("Anna changed the role of boris@example.com from Writer to Editor");
  await expect.element(screen.getByText("Root (deployment administrator)")).toBeVisible();
  await expect.element(screen.getByText("did “something.new”", { exact: false })).toBeVisible();

  await screen.getByRole("button", { name: "Load more" }).click();

  await expect
    .element(screen.getByText("created the tenant B (bakery)", { exact: false }))
    .toBeVisible();
  await expect.element(screen.getByRole("button", { name: "Load more" })).not.toBeInTheDocument();
});

test.each([
  { providerLinked: true, notes: 1 },
  { providerLinked: false, notes: 0 },
])(
  "says that a new password disconnects a connected provider: $providerLinked",
  async ({ providerLinked, notes }) => {
    const screen = await renderApp({
      path: "/t/bakery/profile",
      auth: { getLoginPage: () => loginPage("bakery", "Company login") },
      profile: {
        getMe: () => ({ user: anna, tenant, providerLinked }),
        listMySessions: () => ({}),
      },
    });

    await expect.element(screen.getByLabelText("New password")).toBeVisible();
    expect(
      screen.getByText("A new password also disconnects the login provider.").elements(),
    ).toHaveLength(notes);
  },
);
