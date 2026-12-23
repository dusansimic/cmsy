import { expect, test, vi } from "vitest";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { boris, loginPage, reasonError } from "@/test/fixtures";
import { renderApp } from "@/test/render";

const profile = {
  getMe: () => ({ user: boris, tenant: { slug: "bakery", name: "The Bakery" } }),
};
const invite = { email: "boris@example.com", name: "Boris", tenantName: "The Bakery" };

test("sets up the installation with the token of the link", async () => {
  const completeSetup = vi.fn<(...args: unknown[]) => void>();
  const screen = await renderApp({
    path: "/setup#secret-token",
    setup: {
      getSetupState: () => ({ setupRequired: true }),
      completeSetup: (request) => {
        completeSetup(request.token, request.email, request.name, request.password);
        return { user: boris };
      },
    },
    profile: { getMe: () => ({ user: boris }) },
    tenants: { listTenants: () => ({}) },
  });

  await expect.element(screen.getByRole("heading", { name: "Set up cmsy" })).toBeVisible();
  // The token leaves the address at once.
  await expect.poll(() => screen.router.state.location.hash).toBe("");
  await screen.getByLabelText("Name").fill("Root");
  await screen.getByLabelText("Email").fill("root@example.com");
  const password = screen.getByLabelText("Password", { exact: true });
  await expect.element(password).toHaveAttribute("autocomplete", "new-password");
  await password.fill("short");
  await screen.getByRole("button", { name: "Create account" }).click();
  await expect
    .element(password)
    .toHaveAccessibleDescription("At least 12 characters. Use at least 12 characters.");
  expect(completeSetup).not.toHaveBeenCalled();

  await screen.getByRole("button", { name: "Show password" }).click();
  await expect.element(password).toHaveAttribute("type", "text");
  await password.fill("a long password");
  await screen.getByRole("button", { name: "Create account" }).click();

  await expect.element(screen.getByRole("heading", { level: 1, name: "Tenants" })).toBeVisible();
  expect(completeSetup).toHaveBeenCalledExactlyOnceWith(
    "secret-token",
    "root@example.com",
    "Root",
    "a long password",
  );
});

test("asks for the setup link after a reload", async () => {
  const screen = await renderApp({
    path: "/setup",
    setup: { getSetupState: () => ({ setupRequired: true }) },
  });

  await expect.element(screen.getByRole("heading", { name: "Open the setup link" })).toBeVisible();
});

test("does not offer the setup a second time", async () => {
  const screen = await renderApp({ path: "/setup#token" });

  await expect.element(screen.getByRole("heading", { name: "The setup is done" })).toBeVisible();
});

test("accepts an invite", async () => {
  const getInvite = vi.fn<(...args: unknown[]) => void>();
  const acceptInvite = vi.fn<(...args: unknown[]) => void>();
  const screen = await renderApp({
    path: "/t/bakery/invite#invite-token",
    auth: {
      getLoginPage: () => loginPage("bakery"),
      getInvite: (request) => {
        getInvite(request.token);
        return { ...invite, role: Role.EDITOR };
      },
      acceptInvite: (request) => {
        acceptInvite(request.token, request.name, request.password);
        return { user: boris };
      },
    },
    profile,
  });

  await expect.element(screen.getByRole("heading", { name: "Join The Bakery" })).toBeVisible();
  await expect
    .element(screen.getByText("Choose your name and a password. Your role is Editor."))
    .toBeVisible();
  await expect.poll(() => screen.router.state.location.hash).toBe("");
  await expect.element(screen.getByLabelText("Email")).toHaveValue("boris@example.com");
  await expect.element(screen.getByLabelText("Name")).toHaveValue("Boris");
  await screen.getByLabelText("Password", { exact: true }).fill("a long password");
  await screen.getByRole("button", { name: "Create account" }).click();

  await expect.element(screen.getByRole("heading", { name: "Welcome, Boris" })).toBeVisible();
  expect(getInvite.mock.calls).toEqual([["invite-token"]]);
  expect(acceptInvite).toHaveBeenCalledExactlyOnceWith("invite-token", "Boris", "a long password");
  // The token is not in a key of the cache.
  const keys = screen.scopes
    .get({ tenant: "bakery" })
    .queryClient.getQueryCache()
    .getAll()
    .map((query) => JSON.stringify(query.queryKey));
  expect(keys.join()).not.toContain("invite-token");
});

test("tells that an old invite does not work", async () => {
  const screen = await renderApp({
    path: "/t/bakery/invite#old",
    auth: {
      getLoginPage: () => loginPage("bakery"),
      getInvite: () => {
        throw reasonError(ErrorReason.INVITE_INVALID);
      },
    },
  });

  await expect
    .element(screen.getByRole("heading", { name: "This invite does not work" }))
    .toBeVisible();
});

test("asks to open the link again without a token", async () => {
  const screen = await renderApp({
    path: "/t/bakery/invite",
    auth: { getLoginPage: () => loginPage("bakery") },
  });

  await expect.element(screen.getByRole("heading", { name: "Open the link again" })).toBeVisible();
});

test("sets a new password and shows a used link", async () => {
  const resetPassword = vi.fn<(...args: unknown[]) => void>();
  let used = true;
  const screen = await renderApp({
    path: "/t/bakery/reset#reset-token",
    auth: {
      getLoginPage: () => loginPage("bakery"),
      resetPassword: (request) => {
        resetPassword(request.token);
        if (used) {
          throw reasonError(ErrorReason.INVITE_INVALID);
        }
        return { user: boris };
      },
    },
    profile,
  });

  await expect
    .element(screen.getByText("connect the provider again on your profile page", { exact: false }))
    .toBeVisible();
  await screen.getByLabelText("New password").fill("a long password");
  await screen.getByRole("button", { name: "Set password" }).click();
  await expect
    .element(screen.getByRole("alert"))
    .toHaveTextContent("This link is wrong, used already or too old.");
  await expect.element(screen.getByText("Ask for a new reset link.")).toBeVisible();

  // The same values can be sent again.
  used = false;
  await screen.getByRole("button", { name: "Set password" }).click();

  await expect.element(screen.getByRole("heading", { name: "Welcome, Boris" })).toBeVisible();
  expect(resetPassword.mock.calls).toEqual([["reset-token"], ["reset-token"]]);
});

test("resets the password of the deployment administrator", async () => {
  const screen = await renderApp({ path: "/admin/reset#token" });

  await expect.element(screen.getByRole("heading", { name: "Set a new password" })).toBeVisible();
  // This account has no login provider.
  await expect
    .element(screen.getByText("connect the provider again", { exact: false }))
    .not.toBeInTheDocument();
});

test("leads to the setup from the start page", async () => {
  const screen = await renderApp({
    setup: { getSetupState: () => ({ setupRequired: true }) },
  });

  await expect.element(screen.getByRole("link", { name: "Set up cmsy" })).toBeVisible();
});

test("leads to the administrator sign-in from the start page", async () => {
  const screen = await renderApp();

  await expect.element(screen.getByRole("link", { name: "Administrator sign-in" })).toBeVisible();
});
