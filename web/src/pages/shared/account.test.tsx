import { expect, test, vi } from "vitest";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { anna, boris, loginPage, scopeOf, signInFirst } from "@/test/fixtures";
import { renderApp } from "@/test/render";

const tenantOf = (slug: string) => ({
  slug,
  name: slug === "bakery" ? "The Bakery" : "The Mill",
});

test.each([
  [
    Role.ADMIN,
    [
      "Content",
      "Media",
      "Review",
      "Content types",
      "Languages",
      "Users",
      "API tokens",
      "Webhooks",
      "Audit log",
      "My profile",
    ],
  ],
  [Role.EDITOR, ["Content", "Media", "Review", "Content types", "Languages", "My profile"]],
  [Role.WRITER, ["Content", "Media", "My profile"]],
])("shows the navigation of the role %s", async (role, names) => {
  const screen = await renderApp({
    path: "/t/bakery",
    auth: { getLoginPage: () => loginPage("bakery") },
    profile: { getMe: () => ({ user: { ...anna, role }, tenant: tenantOf("bakery") }) },
  });

  const nav = screen.getByRole("navigation", { name: "Main" });
  await expect.element(nav).toBeVisible();
  expect(
    nav
      .getByRole("link")
      .elements()
      .map((link) => link.textContent),
  ).toEqual(names);
});

test("keeps the data of each tenant apart, and removes it at sign-out", async () => {
  const me = vi.fn<(...args: unknown[]) => void>();
  let signedIn = true;
  const screen = await renderApp({
    path: "/t/bakery",
    auth: {
      getLoginPage: (_, context) => loginPage(scopeOf(context).tenant ?? ""),
      logout: () => {
        signedIn = false;
        return {};
      },
    },
    profile: {
      getMe: (_, context) => {
        const { tenant } = scopeOf(context);
        me(tenant);
        if (!signedIn) {
          throw signInFirst();
        }
        const user = tenant === "bakery" ? anna : boris;
        return { user, tenant: tenantOf(tenant ?? "") };
      },
    },
  });
  await expect.element(screen.getByRole("heading", { name: "Welcome, Anna" })).toBeVisible();

  await screen.router.navigate("/t/mill");
  await expect.element(screen.getByRole("heading", { name: "Welcome, Boris" })).toBeVisible();
  await expect.element(screen.getByText("Anna")).not.toBeInTheDocument();
  expect(me.mock.calls).toEqual([["bakery"], ["mill"]]);

  await screen.getByRole("button", { name: "Sign out" }).click();
  await expect.element(screen.getByRole("heading", { name: "Sign in to The Mill" })).toBeVisible();
  // The sign-out is not an expired session: there is no page to come back to.
  expect(screen.router.state.location.search).toBe("");

  for (const tenant of ["bakery", "mill"]) {
    await expect
      .poll(() =>
        screen.scopes
          .get({ tenant })
          .queryClient.getQueryCache()
          .getAll()
          .filter((query) => query.meta?.["public"] !== true && query.state.data !== undefined),
      )
      .toEqual([]);
  }
});

test("goes to the login page when the session ends", async () => {
  let signedIn = true;
  const screen = await renderApp({
    path: "/t/bakery",
    auth: { getLoginPage: () => loginPage("bakery") },
    profile: {
      getMe: () => {
        if (!signedIn) {
          throw signInFirst();
        }
        return { user: anna, tenant: tenantOf("bakery") };
      },
    },
    users: {
      listUsers: () => {
        signedIn = false;
        throw signInFirst();
      },
      listInvites: () => ({}),
    },
  });

  await screen.getByRole("link", { name: "Users" }).click();

  await expect
    .element(screen.getByRole("heading", { name: "Sign in to The Bakery" }))
    .toBeVisible();
  expect(screen.router.state.location.search).toBe("?next=%2Ft%2Fbakery%2Fusers");
  await expect.element(screen.getByText("anna@example.com")).not.toBeInTheDocument();
});

test("sends the deployment administrator to the admin login", async () => {
  const screen = await renderApp({
    path: "/admin/waiting",
    profile: {
      getMe: () => {
        throw signInFirst();
      },
    },
    tenants: {
      listWaitingUsers: () => {
        throw signInFirst();
      },
    },
  });

  await expect.element(screen.getByRole("heading", { level: 1, name: "Sign in" })).toBeVisible();
  expect(screen.router.state.location.search).toBe("?next=%2Fadmin%2Fwaiting");
});

test.each(["users", "audit"])("refuses the page %s to a writer without a call", async (page) => {
  const list = vi.fn<() => object>(() => ({}));
  const screen = await renderApp({
    path: `/t/bakery/${page}`,
    auth: { getLoginPage: () => loginPage("bakery") },
    profile: {
      getMe: () => ({ user: { ...anna, role: Role.WRITER }, tenant: tenantOf("bakery") }),
    },
    users: { listUsers: list, listInvites: list },
    audit: { listAuditEvents: list },
  });

  await expect.element(screen.getByRole("heading", { name: "Administrators only" })).toBeVisible();
  expect(list).not.toHaveBeenCalled();
});
