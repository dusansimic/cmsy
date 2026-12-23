import { Code } from "@connectrpc/connect";
import { expect, test, vi } from "vitest";
import { ProviderPreset, ProviderProblem, ProviderTestState } from "@/gen/cmsy/v1/providers_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { browser } from "@/lib/browser";
import { anna, reasonError, scopeOf } from "@/test/fixtures";
import { renderApp } from "@/test/render";

type Services = NonNullable<Parameters<typeof renderApp>[0]>;

const callbackUrl = "https://cms.example/auth/callback/k3f9x2";
const keycloak = {
  preset: ProviderPreset.KEYCLOAK,
  address: "https://id.example.com",
  application: "main",
  issuer: "https://id.example.com/realms/main",
  clientId: "cmsy",
  clientSecretSet: true,
  buttonLabel: "Company login",
  enabled: true,
};

function open(provider: Services["provider"]) {
  return renderApp({
    path: "/admin/tenants/bakery/provider",
    profile: { getMe: () => ({ user: { ...anna, role: Role.DEPLOYMENT_ADMIN } }) },
    tenants: {
      listTenants: () => ({ tenants: [{ id: "t1", slug: "bakery", name: "The Bakery" }] }),
    },
    provider: { getProvider: () => ({ callbackUrl }), ...provider },
  });
}

test.each([
  {
    preset: "authentik",
    fields: { "Address of the provider": "https://auth.example.com", "Application slug": "cms" },
    want: { preset: ProviderPreset.AUTHENTIK, address: "https://auth.example.com" },
  },
  {
    preset: "Keycloak",
    fields: { "Address of the provider": "https://id.example.com", Realm: "main" },
    want: { preset: ProviderPreset.KEYCLOAK, application: "main", issuer: "" },
  },
  {
    preset: "Google",
    fields: {},
    want: { preset: ProviderPreset.GOOGLE, address: "", application: "", issuer: "" },
  },
  {
    preset: "Other OpenID Connect",
    fields: { "Issuer address": "https://op.example.com/" },
    want: { preset: ProviderPreset.OIDC, address: "", issuer: "https://op.example.com/" },
  },
])("saves a provider with the preset $preset", async ({ preset, fields, want }) => {
  const saveProvider = vi.fn<(...args: unknown[]) => void>();
  const screen = await open({
    saveProvider: (request, context) => {
      saveProvider({ ...request }, scopeOf(context));
      // The answer of the server has no secret.
      const settings = {
        preset: request.preset,
        address: request.address,
        application: request.application,
        issuer: request.issuer,
        clientId: request.clientId,
      };
      return { settings: { ...settings, clientSecretSet: true, enabled: true }, callbackUrl };
    },
  });
  await expect.element(screen.getByLabelText("Callback address")).toHaveValue(callbackUrl);
  await screen.getByLabelText("Preset").selectOptions(preset);

  for (const name of ["Address of the provider", "Application slug", "Realm", "Issuer address"]) {
    await expect
      .poll(() => screen.getByLabelText(name, { exact: true }).elements().length)
      .toBe(name in fields ? 1 : 0);
  }

  // Without the values it does not save.
  await screen.getByRole("button", { name: "Save provider" }).click();
  await expect
    .element(screen.getByLabelText("Client ID"))
    .toHaveAccessibleDescription("Enter a value.");
  expect(saveProvider).not.toHaveBeenCalled();

  for (const [name, value] of Object.entries(fields)) {
    await screen.getByLabelText(name, { exact: true }).fill(value);
  }
  await screen.getByLabelText("Client ID").fill("cmsy");
  await screen.getByLabelText("Client secret", { exact: true }).fill("top secret");
  await screen.getByLabelText("Allowed email domains").fill("Example.com\nother.org");
  await screen.getByRole("button", { name: "Save provider" }).click();

  await expect.element(screen.getByText("The provider is saved.")).toBeVisible();
  expect(saveProvider).toHaveBeenCalledExactlyOnceWith(
    expect.objectContaining({
      ...want,
      clientId: "cmsy",
      clientSecret: "top secret",
      allowedDomains: ["example.com", "other.org"],
      enabled: true,
      trustEmails: false,
    }),
    { actor: "deployment", tenant: "bakery" },
  );
  // The secret does not stay in the page.
  await expect.element(screen.getByLabelText("Client secret", { exact: true })).toHaveValue("");
});

test("warns about the domain list of authentik and a changed issuer", async () => {
  const screen = await open({
    getProvider: () => ({
      callbackUrl,
      settings: { ...keycloak, preset: ProviderPreset.AUTHENTIK },
    }),
  });
  await expect.element(screen.getByText(/In authentik, select a signing key/)).toBeVisible();
  await expect.element(screen.getByText(/A secret is saved\./)).toBeVisible();
  const trustWarning = screen.getByText("The domain list will refuse most users");

  await screen.getByLabelText("Allowed email domains").fill("example.com");
  await expect.element(trustWarning).toBeVisible();
  await screen.getByLabelText("Trust emails from this provider").click();
  await expect.element(trustWarning).not.toBeInTheDocument();

  const issuerWarning = screen.getByText("Connected accounts are disconnected");
  await expect.element(issuerWarning).not.toBeInTheDocument();
  await screen.getByLabelText("Application slug").fill("other");
  await expect.element(issuerWarning).toBeVisible();
});

test("shows an error of the server at its field", async () => {
  const screen = await open({
    getProvider: () => ({ callbackUrl, settings: keycloak }),
    saveProvider: () => {
      throw reasonError(0, Code.InvalidArgument);
    },
  });

  await screen.getByRole("button", { name: "Save provider" }).click();

  await expect
    .element(screen.getByRole("alert").filter({ hasText: "does not accept" }))
    .toHaveTextContent("The server does not accept these values.");
});

test("deletes the provider after a question", async () => {
  const deleteProvider = vi.fn<(...args: unknown[]) => void>();
  const screen = await open({
    getProvider: () => ({ callbackUrl, settings: keycloak }),
    deleteProvider: () => {
      deleteProvider();
      return {};
    },
  });

  await screen.getByRole("button", { name: "Delete provider" }).click();
  const dialog = screen.getByRole("alertdialog", {
    name: "Delete the login provider of The Bakery?",
  });
  await dialog.getByRole("button", { name: "Delete provider" }).click();

  await expect.element(screen.getByText("The provider is deleted.")).toBeVisible();
  await expect.element(screen.getByLabelText("Client ID")).toHaveValue("");
  await expect
    .element(screen.getByRole("button", { name: "Test sign-in" }))
    .not.toBeInTheDocument();
  expect(deleteProvider).toHaveBeenCalledTimes(1);
});

test("runs the test in a new window and shows the result", async () => {
  const replace = vi.fn<(...args: unknown[]) => void>();
  vi.spyOn(browser, "openWindow").mockReturnValue({ location: { replace }, close: () => {} });
  let polls = 0;
  const screen = await open({
    getProvider: () => ({ callbackUrl, settings: keycloak }),
    startProviderTest: () => ({ url: "https://id.example.com/authorize", testId: "test-1" }),
    getProviderTest: () => {
      polls += 1;
      return polls === 1
        ? { state: ProviderTestState.WAITING }
        : {
            state: ProviderTestState.FAILED,
            problems: [ProviderProblem.EMAIL_NOT_VERIFIED, ProviderProblem.DOMAIN_NOT_ALLOWED],
            claims: { sub: "u-1", email: "anna@other.org" },
          };
    },
  });
  const status = screen.getByText("Waiting for the sign-in in the other window.");

  await screen.getByRole("button", { name: "Test sign-in" }).click();
  await expect.element(status).toBeVisible();

  await expect.element(screen.getByText("The test failed.")).toBeVisible();
  await expect.element(screen.getByText("The email is not verified")).toBeVisible();
  await expect
    .element(screen.getByText("Add the domain to the allowed list", { exact: false }))
    .toBeVisible();
  await expect.element(screen.getByRole("definition").filter({ hasText: "u-1" })).toBeVisible();
  expect(replace).toHaveBeenCalledExactlyOnceWith("https://id.example.com/authorize");
});

test("gives a link when the browser blocks the window, and needs saved settings", async () => {
  vi.spyOn(browser, "openWindow").mockReturnValue(null);
  const screen = await open({
    getProvider: () => ({ callbackUrl, settings: keycloak }),
    startProviderTest: () => ({ url: "https://id.example.com/authorize", testId: "test-1" }),
    getProviderTest: () => ({ state: ProviderTestState.PASSED }),
  });

  await screen.getByRole("button", { name: "Test sign-in" }).click();

  await expect
    .element(screen.getByRole("link", { name: "Open the test window" }))
    .toHaveAttribute("href", "https://id.example.com/authorize");
  await expect.element(screen.getByText("The test passed.")).toBeVisible();

  await screen.getByLabelText("Client ID").fill("changed");
  await expect.element(screen.getByRole("button", { name: "Test sign-in" })).toBeDisabled();
  await expect
    .element(screen.getByText("The test uses the saved settings. Save your changes first."))
    .toBeVisible();
});
