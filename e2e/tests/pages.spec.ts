// The checks of each page: axe in both themes, and no horizontal scroll at
// 320 px. The setup project checks the pages that exist only before the setup.
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import {
  asAdmin,
  asTenant,
  createType,
  createUser,
  expect,
  expectNoViolations,
  expectPage,
  heading,
  person,
  providerSignIn,
  rpc,
  saveProvider,
  settle,
  signIn,
  type Tenant,
  test,
  token,
} from "../fixtures.ts";

type Ready = (page: Page) => Locator;

const title =
  (name: string | RegExp): Ready =>
  (page) =>
    heading(page, name);
const button =
  (name: string): Ready =>
  (page) =>
    page.getByRole("button", { name, exact: true });
const text =
  (value: string): Ready =>
  (page) =>
    page.getByText(value).first();

const withoutSession: [string, string, Ready][] = [
  ["start", "/", (page) => page.getByRole("link", { name: "Administrator sign-in" })],
  ["administrator login", "/admin/login", button("Sign in")],
  ["finished setup", "/setup", title("The setup is done")],
  ["administrator reset", "/admin/reset#a-token", button("Set password")],
  ["test window", "/admin/provider-test?id=1", title("Test sign-in complete")],
  ["unknown tenant", "/t/no-such-site/login", title("Unknown site")],
  ["not found", "/there/is/no/page", title("Page not found")],
];

for (const [name, path, ready] of withoutSession) {
  test(`the ${name} page is accessible`, async ({ page }) => {
    await expectPage(page, path, ready(page));
  });
}

/** A tenant with a provider, an administrator, a waiting person and an invite. */
async function fill(api: APIRequestContext, request: APIRequestContext, tenant: Tenant) {
  await saveProvider(api, tenant);
  const boss = await createUser(api, tenant, "ROLE_ADMIN");
  const writer = await createUser(api, tenant);
  const waiting = person();
  await providerSignIn(request, tenant, waiting);
  const invite = await rpc<{ link: string }>(
    api,
    "UserService/InviteUser",
    { email: `invited-${waiting.sub}@example.com`, role: "ROLE_EDITOR" },
    asAdmin(tenant),
  );
  const reset = await rpc<{ link: string }>(
    api,
    "UserService/CreatePasswordReset",
    { userId: writer.id },
    asAdmin(tenant),
  );
  return { boss, writer, waiting, invite: token(invite.link), reset: token(reset.link) };
}

type Data = Awaited<ReturnType<typeof fill>>;
type Case = (tenant: Tenant, data: Data) => [string, Ready];

const ofTenant: Record<string, Case> = {
  login: (t) => [`/t/${t.slug}/login`, button("Continue with Test provider")],
  "failed provider login": (t) => [
    `/t/${t.slug}/login?error=email_exists`,
    text("An account with this email exists already."),
  ],
  waiting: (t) => [`/t/${t.slug}/waiting`, title("Waiting for approval")],
  invite: (t, data) => [`/t/${t.slug}/invite#${data.invite}`, button("Create account")],
  "wrong invite": (t) => [`/t/${t.slug}/invite#wrong`, title("This invite does not work")],
  "missing link": (t) => [`/t/${t.slug}/invite`, title("Open the link again")],
  reset: (t, data) => [`/t/${t.slug}/reset#${data.reset}`, button("Set password")],
};

for (const [name, make] of Object.entries(ofTenant)) {
  test(`the ${name} page of a tenant is accessible`, async ({ page, request, api, tenant }) => {
    const [path, ready] = make(tenant, await fill(api, request, tenant));
    await expectPage(page, path, ready(page));
  });
}

const ofTenantAdmin: Record<string, Case> = {
  welcome: (t, data) => [`/t/${t.slug}`, title(`Welcome, ${data.boss.name}`)],
  users: (t, data) => [`/t/${t.slug}/users`, text(data.waiting.email)],
  audit: (t, data) => [`/t/${t.slug}/audit`, text(data.writer.email)],
  profile: (t) => [`/t/${t.slug}/profile`, text("This device")],
};

for (const [name, make] of Object.entries(ofTenantAdmin)) {
  test(`the ${name} page of a tenant admin is accessible`, async ({
    page,
    request,
    api,
    tenant,
  }) => {
    const data = await fill(api, request, tenant);
    await signIn(page, tenant, data.boss);
    const [path, ready] = make(tenant, data);
    await expectPage(page, path, ready(page));
  });
}

test("the page for administrators only is accessible", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant));

  await expectPage(page, `/t/${tenant.slug}/users`, heading(page, "Administrators only"));
});

const ofAdmin: Record<string, Case> = {
  tenants: (t) => ["/admin", (page) => page.getByRole("link", { name: t.name })],
  tenant: (t) => [`/admin/tenants/${t.slug}`, button("Delete tenant")],
  "tenant users": (t, data) => [`/admin/tenants/${t.slug}/users`, text(data.waiting.email)],
  provider: (t) => [`/admin/tenants/${t.slug}/provider`, button("Save provider")],
  "waiting users": (_, data) => ["/admin/waiting", text(data.waiting.email)],
  audit: () => ["/admin/audit", text("set up cmsy")],
  profile: () => ["/admin/profile", text("This device")],
};

for (const [name, make] of Object.entries(ofAdmin)) {
  test(`the ${name} page of the deployment admin is accessible`, async ({
    adminPage,
    request,
    api,
    tenant,
  }) => {
    const [path, ready] = make(tenant, await fill(api, request, tenant));
    await expectPage(adminPage, path, ready(adminPage));
  });
}

/** Opens a dialog in both themes and checks it with axe, then its width. */
async function expectDialog(
  page: Page,
  path: string,
  dialog: Locator,
  open: () => Promise<unknown>,
) {
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
    // A new load closes the dialog of the theme before.
    await page.goto("about:blank");
    await page.goto(path);
    await open();
    await expect(dialog).toBeVisible();
    await expectNoViolations(page);
  }

  await page.setViewportSize({ width: 320, height: 720 });
  await settle(page);
  const box = await dialog.boundingBox();
  expect(box).not.toBeNull();
  expect(box!.x).toBeGreaterThanOrEqual(0);
  expect(box!.x + box!.width).toBeLessThanOrEqual(320);
}

const click = (page: Page, name: string) => page.getByRole("button", { name, exact: true }).click();

const dialogs: [name: string, open: string, path: (tenant: Tenant) => string][] = [
  ["Create a tenant", "New tenant", () => "/admin"],
  ["Invite a user", "Invite user", (t) => `/admin/tenants/${t.slug}/users`],
];

for (const [name, open, path] of dialogs) {
  test(`the dialog "${name}" is accessible`, async ({ adminPage: page, tenant }) => {
    const dialog = page.getByRole("dialog", { name });
    await expectDialog(page, path(tenant), dialog, () => click(page, open));
  });
}

/**
 * Content types and languages with all states of their rows: a hidden field, a
 * hidden type and a hidden language. It signs the page in as an administrator.
 */
async function fillContent(page: Page, api: APIRequestContext, tenant: Tenant) {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_ADMIN"));
  const type = await createType(page.request, tenant, {
    name: "product",
    label: "Product",
    titleField: "name",
    previewUrl: "https://example.com/{locale}/products/{slug}",
    public: true,
    fields: [
      { name: "name", label: "Name", required: true, translated: true, text: {} },
      { name: "address", label: "Address", slug: { sourceField: "name" } },
      { name: "price", label: "Price", hidden: true, decimal: {} },
    ],
  });
  await createType(page.request, tenant, { name: "archive", label: "Archive", hidden: true });
  const locale = { code: "sr", name: "Serbian" };
  await rpc(page.request, "LocaleService/AddLocale", locale, asTenant(tenant));
  await rpc(
    page.request,
    "LocaleService/UpdateLocale",
    { ...locale, hidden: true },
    asTenant(tenant),
  );
  return type;
}

const contentPages: Record<string, [path: string, ready: Ready]> = {
  types: ["types", (page) => page.getByRole("link", { name: "Archive" })],
  "new type": ["types/new", button("Review changes")],
  type: ["types/product", button("Delete permanently: Price")],
  "hidden type": ["types/archive", button("Delete permanently")],
  "unknown type": ["types/nothing", title("Unknown content type")],
  languages: ["languages", button("Actions for Serbian")],
};

for (const [name, [path, ready]] of Object.entries(contentPages)) {
  test(`the ${name} page of the content is accessible`, async ({ page, api, tenant }) => {
    await fillContent(page, api, tenant);
    await expectPage(page, `/t/${tenant.slug}/${path}`, ready(page));
  });
}

test("the page for editors only is accessible", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant));

  await expectPage(page, `/t/${tenant.slug}/types`, heading(page, "Editors only"));
});

type ContentDialog = {
  path: string;
  role?: "alertdialog";
  name: string;
  open: (page: Page) => Promise<unknown>;
};

const contentDialogs: ContentDialog[] = [
  { path: "types/product", name: "Add field", open: (page) => click(page, "Add field") },
  {
    path: "types/product",
    name: "Add field",
    open: async (page) => {
      await click(page, "Add field");
      await page.getByRole("button", { name: "Select", exact: true }).click();
      // With the errors of the empty inputs.
      await page.getByRole("dialog").getByRole("button", { name: "Add field" }).click();
    },
  },
  { path: "types/product", name: "Edit field Name", open: (page) => click(page, "Edit Name") },
  {
    path: "types/product",
    name: "Review changes",
    open: async (page) => {
      await page.getByLabel("API name").fill("item");
      await click(page, "Delete permanently: Price");
      await click(page, "Review changes");
    },
  },
  {
    path: "types/archive",
    name: "Delete Archive permanently?",
    open: (page) => click(page, "Delete permanently"),
  },
  {
    path: "types/product",
    role: "alertdialog",
    name: "Leave without saving?",
    open: async (page) => {
      await page.getByLabel("Label", { exact: true }).fill("Goods");
      await page.getByRole("link", { name: "All content types" }).click();
    },
  },
  { path: "languages", name: "Add a language", open: (page) => click(page, "Add language") },
  {
    path: "languages",
    name: "Delete Serbian permanently?",
    open: async (page) => {
      await click(page, "Actions for Serbian");
      await page.getByRole("menuitem", { name: "Delete permanently" }).click();
    },
  },
];

for (const [index, { path, role = "dialog", name, open }] of contentDialogs.entries()) {
  test(`the content dialog ${index + 1}, "${name}", is accessible`, async ({
    page,
    api,
    tenant,
  }) => {
    await fillContent(page, api, tenant);
    const dialog = page.getByRole(role, { name });
    await expectDialog(page, `/t/${tenant.slug}/${path}`, dialog, () => open(page));
  });
}
