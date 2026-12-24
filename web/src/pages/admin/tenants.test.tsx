import { Code } from "@connectrpc/connect";
import { expect, test, vi } from "vitest";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { anna, reasonError, scopeOf, wanda } from "@/test/fixtures";
import { renderApp } from "@/test/render";

const profile = { getMe: () => ({ user: { ...anna, role: Role.DEPLOYMENT_ADMIN } }) };
const bakery = { id: "t1", slug: "bakery", name: "The Bakery", online: true };

test("creates a tenant with a slug from the name", async () => {
  const createTenant = vi.fn<(...args: unknown[]) => void>();
  const screen = await renderApp({
    path: "/admin",
    profile,
    tenants: {
      listTenants: () => ({}),
      createTenant: (request) => {
        if (request.slug === "taken") {
          throw reasonError(ErrorReason.SLUG_TAKEN, Code.AlreadyExists);
        }
        createTenant(request.slug, request.name, request.defaultLocale, request.defaultLocaleName);
        return { tenant: bakery };
      },
    },
  });
  await expect.element(screen.getByText("No tenants")).toBeVisible();
  await screen.getByRole("button", { name: "New tenant" }).click();
  const dialog = screen.getByRole("dialog", { name: "Create a tenant" });
  const slug = dialog.getByLabelText("Slug");

  await dialog.getByLabelText("Name").fill("Đorđe's Bakery");
  await expect.element(slug).toHaveValue("djordje-s-bakery");
  await slug.fill("taken");
  await dialog.getByLabelText("Name").fill("The Bakery");
  // The user changed the slug, so it does not follow the name.
  await expect.element(slug).toHaveValue("taken");
  await dialog.getByRole("button", { name: "Create tenant" }).click();
  await expect.element(slug).toHaveAccessibleDescription(/Another tenant has this slug\./);

  await slug.fill("Not A Slug");
  await dialog.getByLabelText("Default language").fill("english!");
  await dialog.getByRole("button", { name: "Create tenant" }).click();
  await expect
    .element(slug)
    .toHaveAccessibleDescription(/Use lower-case letters, digits and single hyphens\./);
  await expect
    .element(dialog.getByLabelText("Default language"))
    .toHaveAttribute("aria-invalid", "true");

  await slug.fill("bakery");
  await dialog.getByLabelText("Default language").fill("sr-Latn");
  await dialog.getByRole("button", { name: "Create tenant" }).click();

  await expect.element(screen.getByText("The tenant The Bakery is created.")).toBeVisible();
  expect(createTenant).toHaveBeenCalledExactlyOnceWith(
    "bakery",
    "The Bakery",
    "sr-Latn",
    "Serbian (Latin)",
  );
});

test("lists the tenants with their state", async () => {
  const screen = await renderApp({
    path: "/admin",
    profile,
    tenants: {
      listTenants: () => ({
        tenants: [bakery, { id: "t2", slug: "mill", name: "Mill", online: false }],
      }),
    },
  });

  await expect
    .element(screen.getByRole("link", { name: "The Bakery" }))
    .toHaveAttribute("href", "/admin/tenants/bakery");
  await expect.element(screen.getByRole("cell", { name: "Offline" })).toBeVisible();
});

test("warns about a new slug and goes to the new address", async () => {
  let tenant = bakery;
  const screen = await renderApp({
    path: "/admin/tenants/bakery",
    profile,
    tenants: {
      listTenants: () => ({ tenants: [tenant] }),
      updateTenant: (request) => {
        tenant = { ...bakery, slug: request.slug, name: request.name };
        return { tenant };
      },
    },
  });
  await expect.element(screen.getByText("The addresses change")).not.toBeInTheDocument();

  await screen.getByLabelText("Slug").fill("bread");
  await expect
    .element(screen.getByText(/Users sign in at \/t\/bread instead of \/t\/bakery\./))
    .toBeVisible();
  await screen.getByRole("button", { name: "Save" }).click();

  await expect.poll(() => screen.router.state.location.pathname).toBe("/admin/tenants/bread");
  await expect.element(screen.getByText("The tenant is saved.")).toBeVisible();
  await expect.element(screen.getByRole("heading", { level: 1, name: "The Bakery" })).toBeVisible();
});

test("deletes a tenant only after the slug is typed", async () => {
  const deleteTenant = vi.fn<(...args: unknown[]) => void>();
  let tenants = [bakery];
  const screen = await renderApp({
    path: "/admin/tenants/bakery",
    profile,
    tenants: {
      listTenants: () => ({ tenants }),
      deleteTenant: (request) => {
        deleteTenant(request.tenantId, request.confirmSlug);
        tenants = [];
        return {};
      },
    },
  });
  await screen.getByRole("button", { name: "Delete tenant" }).click();
  const dialog = screen.getByRole("dialog", { name: "Delete The Bakery?" });

  await dialog.getByLabelText(/Type the slug/).fill("baker");
  await dialog.getByRole("button", { name: "Delete tenant" }).click();
  await expect
    .element(dialog.getByLabelText(/Type the slug/))
    .toHaveAccessibleDescription("This is not the slug of the tenant.");
  expect(deleteTenant).not.toHaveBeenCalled();

  await dialog.getByLabelText(/Type the slug/).fill("bakery");
  await dialog.getByRole("button", { name: "Delete tenant" }).click();

  await expect.element(screen.getByText("The tenant The Bakery is deleted.")).toBeVisible();
  expect(screen.router.state.location.pathname).toBe("/admin");
  expect(deleteTenant).toHaveBeenCalledExactlyOnceWith("t1", "bakery");
});

test("approves a waiting user in the scope of the tenant of the user", async () => {
  const approve = vi.fn<(...args: unknown[]) => void>();
  const list = vi.fn<(...args: unknown[]) => void>();
  const screen = await renderApp({
    path: "/admin/waiting",
    profile,
    tenants: {
      listWaitingUsers: (_, context) => {
        list(scopeOf(context));
        return {
          users: [{ tenantSlug: "bakery", tenantName: "The Bakery", user: wanda }],
        };
      },
    },
    users: {
      approveUser: (_, context) => {
        approve(scopeOf(context));
        return {};
      },
    },
  });

  await screen.getByRole("button", { name: "Approve Wanda" }).click();
  await screen.getByRole("dialog").getByRole("button", { name: "Approve" }).click();

  await expect.element(screen.getByText("Wanda is approved.")).toBeVisible();
  expect(approve).toHaveBeenCalledExactlyOnceWith({ actor: "deployment", tenant: "bakery" });
  expect(list).toHaveBeenCalledWith({ actor: "deployment", tenant: null });
  await expect.poll(() => list.mock.calls.length).toBe(2);
});

test("saves the limits of a tenant", async () => {
  const setLimits = vi.fn<(...args: unknown[]) => void>();
  const screen = await renderApp({
    path: "/admin/tenants/bakery",
    profile,
    tenants: {
      listTenants: () => ({
        tenants: [
          { ...bakery, limits: { maxContentTypes: 30, maxFields: 100, maxBlockTypes: 50 } },
        ],
      }),
      setTenantLimits: (request) => {
        const { maxContentTypes, maxFields, maxBlockTypes } = request.limits ?? {};
        setLimits(request.tenantId, maxContentTypes, maxFields, maxBlockTypes);
        return {};
      },
    },
  });
  const types = screen.getByLabelText("Maximum number of content types");
  await expect.element(types).toHaveValue("30");

  await types.fill("501");
  await screen.getByRole("button", { name: "Save limits" }).click();
  await expect.element(types).toHaveAccessibleDescription("Enter a whole number from 1 to 500.");
  expect(setLimits).not.toHaveBeenCalled();

  // A content type can have fewer fields than a tenant can have types.
  const fields = screen.getByLabelText("Maximum number of fields in each content type");
  await types.fill("500");
  await fields.fill("401");
  await screen.getByRole("button", { name: "Save limits" }).click();
  await expect.element(fields).toHaveAccessibleDescription(/Enter a whole number from 1 to 300\./);
  expect(setLimits).not.toHaveBeenCalled();

  await fields.fill("100");
  await types.fill("40");
  await screen.getByRole("button", { name: "Save limits" }).click();
  await expect.element(screen.getByText("The limits are saved.")).toBeVisible();
  expect(setLimits).toHaveBeenCalledExactlyOnceWith("t1", 40, 100, 50);
});

test("warns about many database tables", async () => {
  const few = await renderApp({
    path: "/admin",
    profile,
    tenants: { listTenants: () => ({ tenants: [bakery], tableCount: 9999n }) },
  });
  await expect.element(few.getByText("Database tables of all tenants: 9,999")).toBeVisible();
  await expect.element(few.getByText("Backups become slow")).not.toBeInTheDocument();
  await few.unmount();

  const many = await renderApp({
    path: "/admin",
    profile,
    tenants: { listTenants: () => ({ tenants: [bakery], tableCount: 10_000n }) },
  });
  await expect.element(many.getByText("Backups become slow")).toBeVisible();
});
