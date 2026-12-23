import { randomBytes, randomInt } from "node:crypto";
import { fileURLToPath } from "node:url";
import { AxeBuilder } from "@axe-core/playwright";
import {
  type APIRequestContext,
  expect,
  type Locator,
  type Page,
  test as base,
} from "@playwright/test";

/** The session of the deployment admin. The setup project writes it. */
export const adminState = fileURLToPath(new URL("test-results/.auth/admin.json", import.meta.url));
export const admin = {
  name: "Root Admin",
  email: "root@example.com",
  password: "the password of the root admin",
};
/** The password of each user of a test. */
export const password = "a very long password";
const wcag22aa = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"];

export interface Tenant {
  id: string;
  slug: string;
  name: string;
}

export interface Account {
  id: string;
  email: string;
  name: string;
}

export type Role = "ROLE_WRITER" | "ROLE_EDITOR" | "ROLE_ADMIN";

/** A short text that no other test has. */
export const unique = () => randomBytes(4).toString("hex");

interface Fixtures {
  /** API calls of the deployment admin. */
  api: APIRequestContext;
  /** A page in a browser with the session of the deployment admin. */
  adminPage: Page;
  /** A new tenant without users. */
  tenant: Tenant;
}

export const test = base.extend<Fixtures>({
  // Each test has its own client address, so it has its own rate limits.
  // The range 198.18.0.0/15 is for tests.
  // oxlint-disable-next-line no-empty-pattern -- Playwright needs the pattern.
  extraHTTPHeaders: async ({}, provide) => {
    await provide({ "X-Forwarded-For": `198.18.${randomInt(256)}.${randomInt(1, 255)}` });
  },
  api: async ({ playwright, baseURL }, provide) => {
    const api = await playwright.request.newContext({
      baseURL: baseURL!,
      storageState: adminState,
    });
    await provide(api);
    await api.dispose();
  },
  adminPage: async ({ browser }, provide) => {
    const context = await browser.newContext({ storageState: adminState });
    await provide(await context.newPage());
    await context.close();
  },
  tenant: async ({ api }, provide) => {
    await provide(await createTenant(api));
  },
});

export { expect };

/** Calls a method of the RPC API, for example "TenantService/CreateTenant". */
export async function rpc<Result = object>(
  request: APIRequestContext,
  method: string,
  data: object = {},
  headers: Record<string, string> = {},
): Promise<Result> {
  const response = await request.post(`/rpc/cmsy.v1.${method}`, { data, headers });
  expect(response.ok(), `${method}: ${await response.text()}`).toBe(true);
  // The tests trust the server. A wrong shape fails at the assertion that uses it.
  const result: Result = await response.json();
  return result;
}

/** The headers of a call of the deployment admin about a tenant. */
export const asAdmin = (tenant: Tenant) => ({
  "Cmsy-Actor": "deployment",
  "Cmsy-Tenant": tenant.slug,
});

/** The headers of a call of the tenant. */
export const asTenant = (tenant: Tenant) => ({ "Cmsy-Tenant": tenant.slug });

export async function createTenant(api: APIRequestContext): Promise<Tenant> {
  const id = unique();
  const { tenant } = await rpc<{ tenant: Tenant }>(
    api,
    "TenantService/CreateTenant",
    { slug: `site-${id}`, name: `Site ${id}`, defaultLocale: "en" },
    { "Cmsy-Actor": "deployment" },
  );
  return tenant;
}

/** A link of the server has its secret in the fragment. */
export const token = (link: string) => new URL(link).hash.slice(1);

/** Makes an active user with a password: an invite that is accepted. */
export async function createUser(
  api: APIRequestContext,
  tenant: Tenant,
  role: Role = "ROLE_WRITER",
): Promise<Account> {
  const id = unique();
  const email = `user-${id}@example.com`;
  const name = `User ${id}`;
  const { link } = await rpc<{ link: string }>(
    api,
    "UserService/InviteUser",
    { email, role },
    asAdmin(tenant),
  );
  // Accepting signs in. The cookie of a tenant does not change the session of the
  // deployment admin, so the same calls can do it.
  const { user } = await rpc<{ user: Account }>(
    api,
    "AuthService/AcceptInvite",
    { token: token(link), name, password },
    asTenant(tenant),
  );
  return { id: user.id, email, name };
}

/** Signs the browser of the page in, without the login page. */
export async function signIn(page: Page, tenant: Tenant, user: Account) {
  await rpc(page.request, "AuthService/Login", { email: user.email, password }, asTenant(tenant));
}

export async function fillLogin(page: Page, email: string, secret: string = password) {
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Password", { exact: true }).fill(secret);
  await page.getByRole("button", { name: "Sign in" }).click();
}

export const heading = (page: Page, name: string | RegExp) =>
  page.getByRole("heading", { level: 1, name, exact: typeof name === "string" });

/** The parts of a content type that the tests change. The server gives the rest. */
export interface ContentType {
  id: string;
  name: string;
  hidden?: boolean;
  fields: { id: string; name: string; hidden?: boolean }[];
}

/** Makes a content type with the rights of the signed-in user of the request. */
export async function createType(
  request: APIRequestContext,
  tenant: Tenant,
  type: { name: string; label: string; [setting: string]: unknown },
): Promise<ContentType> {
  const change = { type: { kind: "CONTENT_TYPE_KIND_COLLECTION", ...type } };
  const { plan } = await rpc<{ plan: { hash: string } }>(
    request,
    "SchemaService/PlanChange",
    { change },
    asTenant(tenant),
  );
  const made = await rpc<{ type: ContentType }>(
    request,
    "SchemaService/ApplyChange",
    { change, planHash: plan.hash },
    asTenant(tenant),
  );
  return made.type;
}

/** The client of the test login provider. */
export const oidcClient = { id: "cmsy-test", secret: "cmsy-test-secret" };

/** The issuer of one tenant at the test login provider. */
export const issuer = (tenant: Tenant) => `${process.env.E2E_OIDC_URL}/${tenant.slug}`;

export async function saveProvider(api: APIRequestContext, tenant: Tenant, settings: object = {}) {
  await rpc(
    api,
    "ProviderService/SaveProvider",
    {
      preset: "PROVIDER_PRESET_OIDC",
      issuer: issuer(tenant),
      clientId: oidcClient.id,
      clientSecret: oidcClient.secret,
      buttonLabel: "Test provider",
      enabled: true,
      ...settings,
    },
    asAdmin(tenant),
  );
}

export interface Person {
  sub: string;
  email: string;
  name: string;
}

export function person(domain = "example.com"): Person {
  const id = unique();
  return { sub: `sub-${id}`, email: `person-${id}@${domain}`, name: `Person ${id}` };
}

/** Logs in on the page of the test login provider. */
export async function answerProvider(page: Page, who: Person) {
  await expect(heading(page, "Test login provider")).toBeVisible();
  await page.getByLabel("Subject").fill(who.sub);
  await page.getByLabel("Email", { exact: true }).fill(who.email);
  await page.getByLabel("Name").fill(who.name);
  await page.getByRole("button", { name: "Log in" }).click();
}

/** A login with the provider without pages. It returns the address at the end. */
export async function providerSignIn(request: APIRequestContext, tenant: Tenant, who: Person) {
  const { url } = await rpc<{ url: string }>(
    request,
    "AuthService/StartProviderLogin",
    {},
    asTenant(tenant),
  );
  const address = new URL(url);
  for (const [key, value] of Object.entries({ ...who, email_verified: "true" })) {
    address.searchParams.set(key, value);
  }
  const response = await request.get(address.href);
  expect(response.ok()).toBe(true);
  return new URL(response.url());
}

/** Waits until no animation runs, so that the colors are the final ones. */
export async function settle(page: Page) {
  await page.waitForFunction(() =>
    document.getAnimations().every((animation) => animation.playState !== "running"),
  );
}

export async function expectNoViolations(page: Page) {
  await settle(page);
  const { violations } = await new AxeBuilder({ page }).withTags(wcag22aa).analyze();
  expect(violations).toEqual([]);
}

/**
 * Opens the page in the light and the dark theme and checks it with axe. Then it
 * checks that a window of 320 px needs no horizontal scroll. ready is an element
 * that is there when the data of the page is there.
 */
export async function expectPage(page: Page, path: string, ready: Locator) {
  const problems: string[] = [];
  page.on("pageerror", (error) => problems.push(error.message));
  page.on("console", (message) => {
    if (message.text().includes("Content Security Policy")) {
      problems.push(message.text());
    }
  });

  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
    // A new load: an address with another fragment would not load the page again.
    await page.goto("about:blank");
    await page.goto(path);
    await expect(ready).toBeVisible();
    // The app follows the system theme. Make sure that this run tests that theme.
    await expect(page.locator("html")).toHaveCSS("color-scheme", colorScheme);
    await expectNoViolations(page);
  }

  await page.setViewportSize({ width: 320, height: 720 });
  await expect(ready).toBeVisible();
  await settle(page);
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow, "the page is wider than 320 px").toBeLessThanOrEqual(0);
  expect(problems).toEqual([]);
}

/** Presses Tab until the element has the focus. */
export async function tabTo(page: Page, target: Locator) {
  await expect(target).toBeVisible();
  for (let presses = 0; presses < 40; presses++) {
    if (await target.evaluate((element) => element === document.activeElement)) {
      return;
    }
    await page.keyboard.press("Tab");
  }
  await expect(target).toBeFocused();
}
