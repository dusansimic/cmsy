import { Code } from "@connectrpc/connect";
import { expect, test, vi } from "vitest";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { browser } from "@/lib/browser";
import { boris, loginPage, reasonError, scopeOf, signInFirst } from "@/test/fixtures";
import { renderApp } from "@/test/render";

const auth = { getLoginPage: () => loginPage("bakery") };
const profile = {
  getMe: () => ({ user: boris, tenant: { slug: "bakery", name: "The Bakery" } }),
};

async function fill(screen: Awaited<ReturnType<typeof renderApp>>) {
  await screen.getByLabelText("Email").fill("boris@example.com");
  await screen.getByLabelText("Password", { exact: true }).fill("a long password");
  await screen.getByRole("button", { name: "Sign in" }).click();
}

test("logs in with the tenant header and goes to the start page", async () => {
  const login = vi.fn<(...args: unknown[]) => void>();
  const screen = await renderApp({
    path: "/t/bakery/login",
    auth: {
      ...auth,
      login: (request, context) => {
        login(request.email, scopeOf(context));
        return { user: boris };
      },
    },
    profile,
  });

  await expect
    .element(screen.getByRole("heading", { level: 1, name: "Sign in to The Bakery" }))
    .toBeVisible();
  await expect.element(screen.getByLabelText("Email")).toHaveAttribute("autocomplete", "username");
  await expect
    .element(screen.getByLabelText("Password", { exact: true }))
    .toHaveAttribute("autocomplete", "current-password");
  await fill(screen);

  await expect.element(screen.getByRole("heading", { name: "Welcome, Boris" })).toBeVisible();
  expect(login).toHaveBeenCalledExactlyOnceWith("boris@example.com", {
    actor: null,
    tenant: "bakery",
  });
});

test("checks the fields before it calls the server", async () => {
  const login = vi.fn<() => { user: typeof boris }>(() => ({ user: boris }));
  const screen = await renderApp({ path: "/t/bakery/login", auth: { ...auth, login } });

  await screen.getByRole("button", { name: "Sign in" }).click();

  const email = screen.getByLabelText("Email");
  await expect.element(email).toHaveAccessibleDescription("Enter a value.");
  await expect.element(email).toHaveAttribute("aria-invalid", "true");
  await expect.element(email).toHaveFocus();
  expect(login).not.toHaveBeenCalled();
});

test.each([
  [
    reasonError(ErrorReason.INVALID_CREDENTIALS, Code.Unauthenticated),
    "The email or the password is wrong.",
  ],
  [
    reasonError(ErrorReason.RATE_LIMITED, Code.ResourceExhausted, 125),
    "Too many attempts. Try again in 2 minutes 5 seconds.",
  ],
])("shows the error of the server: %s", async (error, text) => {
  const screen = await renderApp({
    path: "/t/bakery/login",
    auth: {
      ...auth,
      login: () => {
        throw error;
      },
    },
  });

  await fill(screen);

  await expect.element(screen.getByRole("alert")).toHaveTextContent(text);
  await expect.element(screen.getByText("server text")).not.toBeInTheDocument();
  // A wrong password is not the end of a session.
  expect(screen.router.state.location.pathname).toBe("/t/bakery/login");
});

test("shows the waiting page for an account without approval", async () => {
  const screen = await renderApp({
    path: "/t/bakery/login",
    auth: {
      ...auth,
      login: () => {
        throw reasonError(ErrorReason.ACCOUNT_PENDING, Code.PermissionDenied);
      },
    },
  });

  await fill(screen);

  await expect
    .element(screen.getByRole("heading", { level: 1, name: "Waiting for approval" }))
    .toBeVisible();
});

test("comes back to the page that needed the login", async () => {
  let signedIn = false;
  const screen = await renderApp({
    path: "/t/bakery/profile",
    auth: {
      ...auth,
      login: () => {
        signedIn = true;
        return { user: boris };
      },
    },
    profile: {
      getMe: () => {
        if (!signedIn) {
          throw signInFirst();
        }
        return profile.getMe();
      },
      listMySessions: () => ({ sessions: [] }),
    },
  });

  await expect
    .element(screen.getByRole("heading", { name: "Sign in to The Bakery" }))
    .toBeVisible();
  expect(screen.router.state.location.search).toBe("?next=%2Ft%2Fbakery%2Fprofile");
  await fill(screen);

  await expect.element(screen.getByRole("heading", { name: "My profile" })).toBeVisible();
});

test("shows the error of the provider and starts its login", async () => {
  const assign = vi.spyOn(browser, "assign").mockImplementation(() => {});
  const screen = await renderApp({
    path: "/t/bakery/login?error=email_exists",
    auth: {
      getLoginPage: () => loginPage("bakery", "Company login"),
      startProviderLogin: () => ({ url: "https://id.example.com/authorize" }),
    },
  });

  await expect
    .element(screen.getByRole("alert"))
    .toMatchTextContent("An account with this email exists already.");
  await screen.getByRole("button", { name: "Continue with Company login" }).click();

  await expect.poll(() => assign.mock.calls).toEqual([["https://id.example.com/authorize"]]);
});

test("does not show a text from the address", async () => {
  const screen = await renderApp({ path: "/t/bakery/login?error=Call+this+number", auth });

  await expect
    .element(screen.getByRole("alert"))
    .toMatchTextContent("The sign-in with the provider failed.");
  await expect.element(screen.getByText("Call this number")).not.toBeInTheDocument();
});

test("shows a clear page for an unknown tenant", async () => {
  const screen = await renderApp({
    path: "/t/nothing/login",
    auth: {
      getLoginPage: () => {
        throw reasonError(ErrorReason.UNSPECIFIED, Code.NotFound);
      },
    },
  });

  await expect.element(screen.getByRole("heading", { name: "Unknown site" })).toBeVisible();
});

test("logs in the deployment administrator with the actor header", async () => {
  const login = vi.fn<(...args: unknown[]) => void>();
  const screen = await renderApp({
    path: "/admin/login",
    auth: {
      login: (_, context) => {
        login(scopeOf(context));
        return { user: boris };
      },
    },
    profile: { getMe: () => ({ user: boris }) },
    tenants: { listTenants: () => ({}) },
  });

  await fill(screen);

  await expect.element(screen.getByRole("heading", { level: 1, name: "Tenants" })).toBeVisible();
  expect(login).toHaveBeenCalledExactlyOnceWith({ actor: "deployment", tenant: null });
});
