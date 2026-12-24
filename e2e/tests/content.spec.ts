// Content types and languages.
import type { Locator, Page } from "@playwright/test";
import {
  asTenant,
  createType,
  createUser,
  expect,
  heading,
  refused,
  session,
  signIn,
  type Tenant,
  test,
  unique,
  visit,
  reload,
} from "../fixtures.ts";

const fieldItems = (page: Page) => page.getByRole("list", { name: "Fields" }).getByRole("listitem");
const fieldItem = (page: Page, label: string) =>
  fieldItems(page).filter({
    has: page.getByRole("button", { name: `Edit ${label}`, exact: true }),
  });
const button = (within: Page | Locator, name: string) =>
  within.getByRole("button", { name, exact: true });
const input = (within: Page | Locator, label: string) => within.getByLabel(label, { exact: true });
const selected = (select: Locator) => select.getByRole("option", { selected: true });
const reviewDialog = (page: Page) => page.getByRole("dialog", { name: "Review changes" });

async function review(page: Page) {
  await button(page, "Review changes").click();
  await expect(reviewDialog(page)).toBeVisible();
  return reviewDialog(page);
}

async function apply(page: Page, notice: string) {
  await button(reviewDialog(page), "Apply changes").click();
  await expect(page.getByText(notice)).toBeVisible();
  await expect(reviewDialog(page)).toBeHidden();
}

async function addField(
  page: Page,
  kind: string,
  label: string,
  settings?: (dialog: Locator) => Promise<unknown>,
) {
  await button(page, "Add field").click();
  const dialog = page.getByRole("dialog", { name: "Add field" });
  await button(dialog, kind).click();
  await input(dialog, "Label").fill(label);
  await settings?.(dialog);
  await button(dialog, "Add field").click();
  await expect(dialog).toBeHidden();
}

// A field of each kind is in one of three types. One test for all of them is too
// slow in WebKit.

/** Starts the form of the type "Product". */
async function startProduct(page: Page, tenant: Tenant) {
  await visit(page, `/t/${tenant.slug}/types`);
  await page.getByRole("link", { name: "New content type" }).click();
  await input(page, "Label").fill("Product");
  await expect(input(page, "API name")).toHaveValue("product");
}

/** Creates the type, loads it again and checks the values of the type. */
async function createProduct(page: Page, tenant: Tenant, names: string[]) {
  const dialog = await review(page);
  await expect(dialog.getByRole("listitem")).toHaveText(["Create the content type."]);
  await apply(page, "The content type Product is created.");
  await expect(page).toHaveURL(`/t/${tenant.slug}/types/product`);

  await reload(page);
  await expect(heading(page, "Product")).toBeVisible();
  await expect(input(page, "Label")).toHaveValue("Product");
  await expect(input(page, "API name")).toHaveValue("product");
  await expect(input(page, "Hidden")).not.toBeChecked();
  await expect(input(page, "Public without a token")).not.toBeChecked();
  await expect(fieldItems(page)).toContainText(names);
}

/** Opens a field and checks its settings. */
async function checkField(
  page: Page,
  label: string,
  kind: string,
  check: (dialog: Locator) => unknown,
) {
  await expect(fieldItem(page, label)).toContainText(kind);
  await button(page, `Edit ${label}`).click();
  const edit = page.getByRole("dialog", { name: `Edit field ${label}` });
  await expect(input(edit, "Label")).toHaveValue(label);
  await check(edit);
  await button(edit, "Cancel").click();
  await expect(edit).toBeHidden();
}

test("creates a type with each kind of text field, and keeps each setting", async ({
  page,
  api,
  tenant,
}) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  await startProduct(page, tenant);
  const preview = "https://example.com/{locale}/products/{slug}";
  await input(page, "Preview address").fill(preview);

  await addField(page, "Text", "Title", async (dialog) => {
    await input(dialog, "Maximum length").fill("80");
    await input(dialog, "Pattern").fill("[A-Z].*");
    await input(dialog, "Unique").check();
    await input(dialog, "Required").check();
  });
  await addField(page, "Text", "Contact", (dialog) =>
    input(dialog, "Format").selectOption({ label: "Email address" }),
  );
  await addField(page, "Long text", "Summary", async (dialog) => {
    await input(dialog, "Maximum length").fill("1000");
    await input(dialog, "Translated").check();
  });
  await addField(page, "Rich text", "Body");
  await addField(page, "Slug", "Address", (dialog) =>
    input(dialog, "Made from").selectOption({ label: "Title" }),
  );
  await input(page, "Title field").selectOption({ label: "Title" });

  await createProduct(page, tenant, ["title", "contact", "summary", "body", "address"]);
  await expect(input(page, "Preview address")).toHaveValue(preview);
  await expect(selected(input(page, "Title field"))).toHaveText("Title");

  await checkField(page, "Title", "Text", async (edit) => {
    await expect(input(edit, "Maximum length")).toHaveValue("80");
    await expect(input(edit, "Pattern")).toHaveValue("[A-Z].*");
    await expect(input(edit, "Unique")).toBeChecked();
    await expect(input(edit, "Required")).toBeChecked();
    await expect(input(edit, "Translated")).not.toBeChecked();
  });
  await checkField(page, "Contact", "Text", (edit) =>
    expect(selected(input(edit, "Format"))).toHaveText("Email address"),
  );
  await checkField(page, "Summary", "Long text", async (edit) => {
    await expect(input(edit, "Maximum length")).toHaveValue("1000");
    await expect(input(edit, "Translated")).toBeChecked();
    await expect(input(edit, "Required")).not.toBeChecked();
  });
  await checkField(page, "Body", "Rich text", (edit) =>
    expect(input(edit, "API name")).toHaveValue("body"),
  );
  await checkField(page, "Address", "Slug", (edit) =>
    expect(selected(input(edit, "Made from"))).toHaveText("Title"),
  );
  // The server gives back exactly what the page sends.
  await expect((await review(page)).getByText("There are no changes.")).toBeVisible();
});

test("creates a type with number, yes or no and date fields, and keeps each setting", async ({
  page,
  api,
  tenant,
}) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  await startProduct(page, tenant);

  await addField(page, "Integer", "Stock", async (dialog) => {
    await input(dialog, "Minimum").fill("0");
    await input(dialog, "Maximum").fill("100");
  });
  await addField(page, "Decimal number", "Price", async (dialog) => {
    await input(dialog, "Minimum").fill("0.5");
    await input(dialog, "Maximum").fill("99.95");
  });
  await addField(page, "Yes or no", "Available");
  await addField(page, "Date", "Released");
  await addField(page, "Date and time", "Checked on", (dialog) =>
    input(dialog, "Help text").fill("The last check of the stock."),
  );

  await createProduct(page, tenant, ["stock", "price", "available", "released", "checked_on"]);

  await checkField(page, "Stock", "Integer", async (edit) => {
    await expect(input(edit, "Minimum")).toHaveValue("0");
    await expect(input(edit, "Maximum")).toHaveValue("100");
  });
  await checkField(page, "Price", "Decimal number", async (edit) => {
    await expect(input(edit, "Minimum")).toHaveValue("0.5");
    await expect(input(edit, "Maximum")).toHaveValue("99.95");
  });
  await checkField(page, "Available", "Yes or no", (edit) =>
    expect(input(edit, "API name")).toHaveValue("available"),
  );
  await checkField(page, "Released", "Date", (edit) =>
    expect(input(edit, "API name")).toHaveValue("released"),
  );
  await checkField(page, "Checked on", "Date and time", (edit) =>
    expect(input(edit, "Help text")).toHaveValue("The last check of the stock."),
  );
  // The server gives back exactly what the page sends.
  await expect((await review(page)).getByText("There are no changes.")).toBeVisible();
});

test("creates a type with select and relation fields, and keeps each setting", async ({
  page,
  api,
  tenant,
}) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  await createType(page.request, tenant, { name: "category", label: "Category" });
  await startProduct(page, tenant);

  await addField(page, "Select", "Colors", async (dialog) => {
    await input(dialog, "Value 1").fill("red");
    await input(dialog, "Label 1").fill("Red");
    await button(dialog, "Add option").click();
    await input(dialog, "Value 2").fill("blue");
    await input(dialog, "Label 2").fill("Blue");
    await input(dialog, "More than one option").check();
  });
  await addField(page, "Relation", "Categories", async (dialog) => {
    await input(dialog, "Target content type").selectOption({ label: "Category" });
    await input(dialog, "More than one entry").check();
  });

  await createProduct(page, tenant, ["colors", "categories"]);

  await checkField(page, "Colors", "Select", async (edit) => {
    await expect(input(edit, "Value 1")).toHaveValue("red");
    await expect(input(edit, "Label 1")).toHaveValue("Red");
    await expect(input(edit, "Value 2")).toHaveValue("blue");
    await expect(input(edit, "Label 2")).toHaveValue("Blue");
    await expect(input(edit, "More than one option")).toBeChecked();
  });
  await checkField(page, "Categories", "Relation", async (edit) => {
    await expect(selected(input(edit, "Target content type"))).toHaveText("Category");
    await expect(input(edit, "More than one entry")).toBeChecked();
  });

  // The server gives back exactly what the page sends.
  await expect((await review(page)).getByText("There are no changes.")).toBeVisible();
});

const product = {
  name: "product",
  label: "Product",
  titleField: "name",
  fields: [
    { name: "name", label: "Name", text: {} },
    { name: "price", label: "Price", integer: {} },
  ],
};

test("renames a field and the type", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  await createType(page.request, tenant, product);
  const types = `/t/${tenant.slug}/types`;
  await visit(page, `${types}/product`);

  await input(page, "API name").fill("item");
  await expect(
    page.getByText(
      "Websites that use the old name “product” in the content API stop getting the data.",
    ),
  ).toBeVisible();
  await button(page, "Edit Name").click();
  const field = page.getByRole("dialog", { name: "Edit field Name" });
  await input(field, "API name").fill("title");
  await expect(
    field.getByText(
      "Websites that use the old name “name” in the content API stop getting the data.",
    ),
  ).toBeVisible();
  await button(field, "Update field").click();

  const dialog = await review(page);
  const warning = "Websites that use the old name in the content API stop getting the data.";
  await expect(dialog.getByRole("listitem")).toHaveText([
    `Change the API name of the type to “item”. ${warning}`,
    `Rename the field “name” to “title”. ${warning}`,
  ]);
  await apply(page, "The content type Product is saved.");
  await expect(page).toHaveURL(`${types}/item`);

  await reload(page);
  await expect(input(page, "API name")).toHaveValue("item");
  await expect(fieldItem(page, "Name").getByText("title", { exact: true })).toBeVisible();
  await expect(selected(input(page, "Title field"))).toHaveText("Name");

  await visit(page, `${types}/product`);
  await expect(heading(page, "Unknown content type")).toBeVisible();
});

test("hides a field and shows it again", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  await createType(page.request, tenant, product);
  await visit(page, `/t/${tenant.slug}/types/product`);
  const price = fieldItem(page, "Price");

  await button(page, "Hide Price").click();
  const hide = await review(page);
  await expect(hide.getByRole("listitem")).toHaveText(["Hide the field “price”. The data stays."]);
  await apply(page, "The content type Product is saved.");
  await reload(page);
  await expect(price.getByText("Hidden", { exact: true })).toBeVisible();

  await button(page, "Show Price").click();
  const show = await review(page);
  await expect(show.getByRole("listitem")).toHaveText(["Show the field “price” again."]);
  await apply(page, "The content type Product is saved.");
  await reload(page);
  await expect(button(page, "Hide Price")).toBeVisible();
  await expect(price.getByText("Hidden", { exact: true })).toBeHidden();
});

test("only an administrator deletes permanently", async ({ page, api, tenant, browser }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const [name, price] = product.fields;
  const type = await createType(page.request, tenant, {
    ...product,
    fields: [name, { ...price, hidden: true }],
  });
  const archive = await createType(page.request, tenant, {
    name: "archive",
    label: "Archive",
    hidden: true,
  });
  const types = `/t/${tenant.slug}/types`;

  await visit(page, `${types}/product`);
  await expect(button(page, "Show Price")).toBeVisible();
  await expect(button(page, "Delete permanently: Price")).toBeHidden();
  await visit(page, `${types}/archive`);
  await expect(input(page, "Hidden")).toBeChecked();
  await expect(button(page, "Delete permanently")).toBeHidden();
  await expect(page.getByRole("heading", { name: "Delete content type" })).toBeHidden();

  // The same calls without the UI.
  const [kept, deleted] = type.fields;
  const change = { type: { ...type, fields: [kept] }, deleteFieldIds: [deleted!.id] };
  const planned = await page.request.post("/rpc/cmsy.v1.SchemaService/PlanChange", {
    data: { change },
    headers: asTenant(tenant),
  });
  expect(planned.status()).toBe(200);
  const { plan }: { plan: { hash: string; steps: object[] } } = await planned.json();
  expect(plan.steps).toMatchObject([
    { kind: "CHANGE_STEP_KIND_DELETE_FIELD", fieldName: "price", needsAdmin: true },
  ]);
  const applying = { change, planHash: plan.hash, confirmNames: ["price"] };
  expect(await refused(page.request, tenant, "SchemaService/ApplyChange", applying)).toEqual({
    code: "permission_denied",
    reason: "ERROR_REASON_ADMIN_REQUIRED",
  });
  const deletion = { typeId: archive.id, confirmName: "archive" };
  expect(
    await refused(page.request, tenant, "SchemaService/DeleteContentType", deletion),
  ).toMatchObject({ code: "permission_denied" });
  expect(
    await refused(page.request, tenant, "SchemaService/PlanTypeDeletion", { typeId: archive.id }),
  ).toMatchObject({ code: "permission_denied" });

  const { page: boss } = await session(browser, api, tenant, "ROLE_ADMIN");
  await visit(boss, `${types}/product`);
  await button(boss, "Delete permanently: Price").click();
  await expect(boss.getByText("Will be deleted")).toBeVisible();
  const dialog = await review(boss);
  await expect(dialog.getByRole("listitem")).toContainText(
    "Delete the field “price” and its data permanently.",
  );
  await expect(dialog.getByText("Deletes data")).toBeVisible();
  await expect(dialog.getByText("Needs an administrator")).toBeVisible();
  await input(dialog, "Type “price” to confirm").fill("prices");
  await button(dialog, "Apply changes").click();
  await expect(dialog.getByText("This is not the name.")).toBeVisible();
  await input(dialog, "Type “price” to confirm").fill("price");
  await apply(boss, "The content type Product is saved.");
  await reload(boss);
  await expect(fieldItems(boss)).toContainText(["name"]);
  await expect(button(boss, "Edit Price")).toBeHidden();

  await visit(boss, `${types}/archive`);
  await button(boss, "Delete permanently").click();
  const remove = boss.getByRole("dialog", { name: "Delete Archive permanently?" });
  await expect(remove.getByText("0 entries are deleted with the type.")).toBeVisible();
  await remove.getByLabel("Type the API name “archive” to confirm").fill("product");
  await button(remove, "Delete permanently").click();
  await expect(remove.getByText("This is not the name.")).toBeVisible();
  await remove.getByLabel("Type the API name “archive” to confirm").fill("archive");
  await button(remove, "Delete permanently").click();
  await expect(boss.getByText("The content type Archive is deleted.")).toBeVisible();
  await expect(boss).toHaveURL(types);
  await expect(boss.getByRole("link", { name: "Product" })).toBeVisible();
  await expect(boss.getByRole("link", { name: "Archive" })).toBeHidden();
  await boss.context().close();
});

test("tells the second editor that somebody changed the type", async ({
  page,
  api,
  tenant,
  browser,
}) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  await createType(page.request, tenant, product);
  const { page: other } = await session(browser, api, tenant, "ROLE_EDITOR");
  const path = `/t/${tenant.slug}/types/product`;
  await visit(page, path);
  await visit(other, path);

  // The other editor has the plan already.
  await input(other, "Label").fill("Goods");
  const planned = await review(other);
  await input(page, "Label").fill("Bread");
  await review(page);
  await apply(page, "The content type Bread is saved.");

  await button(planned, "Apply changes").click();
  await expect(planned.getByText("Somebody changed this content type")).toBeVisible();
  await button(planned, "Load the new version").click();
  await expect(planned).toBeHidden();
  await expect(heading(other, "Bread")).toBeVisible();
  await expect(input(other, "Label")).toHaveValue("Bread");

  // The other editor has no plan yet.
  await input(page, "Label").fill("Cake");
  await review(page);
  await apply(page, "The content type Cake is saved.");
  await input(other, "Label").fill("Goods");
  await button(other, "Review changes").click();
  await expect(other.getByText("Somebody changed this content type")).toBeVisible();
  await expect(reviewDialog(other)).toBeHidden();
  await button(other, "Load the new version").click();
  await expect(input(other, "Label")).toHaveValue("Cake");
  await other.context().close();
});

async function languageAction(page: Page, name: string, action: string) {
  await button(page, `Actions for ${name}`).click();
  await page.getByRole("menuitem", { name: action, exact: true }).click();
}

const languageRow = (page: Page, name: string) =>
  page.getByRole("row").filter({ has: button(page, `Actions for ${name}`) });

test("adds, hides and deletes a language", async ({ page, api, tenant, browser }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  await visit(page, `/t/${tenant.slug}/languages`);

  await button(page, "Add language").click();
  const add = page.getByRole("dialog", { name: "Add a language" });
  await input(add, "Code").fill("sr");
  // The name follows the code.
  await expect(input(add, "Name")).toHaveValue("Serbian");
  await button(add, "Add language").click();
  await expect(page.getByText("The language Serbian is added.")).toBeVisible();

  await languageAction(page, "Serbian", "Make default");
  await button(page.getByRole("alertdialog"), "Make default").click();
  await expect(page.getByText("Serbian is the default language.")).toBeVisible();
  await expect(languageRow(page, "Serbian")).toContainText("Default");
  await expect(languageRow(page, "en")).not.toContainText("Default");

  await languageAction(page, "en", "Hide");
  await button(page.getByRole("alertdialog", { name: "Hide en?" }), "Hide").click();
  await expect(page.getByText("en is hidden.")).toBeVisible();
  await expect(languageRow(page, "en")).toContainText("Hidden");

  // An editor cannot delete.
  await button(page, "Actions for en").click();
  await expect(page.getByRole("menuitem")).toHaveText(["Rename", "Show"]);
  await page.keyboard.press("Escape");
  const deletion = { code: "en", confirmCode: "en" };
  expect(await refused(page.request, tenant, "LocaleService/DeleteLocale", deletion)).toMatchObject(
    { code: "permission_denied" },
  );
  expect(
    await refused(page.request, tenant, "LocaleService/PlanLocaleDeletion", { code: "en" }),
  ).toMatchObject({ code: "permission_denied" });

  const { page: boss } = await session(browser, api, tenant, "ROLE_ADMIN");
  await visit(boss, `/t/${tenant.slug}/languages`);
  await languageAction(boss, "en", "Delete permanently");
  const remove = boss.getByRole("dialog", { name: "Delete en permanently?" });
  await expect(remove.getByText("0 entries have a translation in this language.")).toBeVisible();
  await remove.getByLabel("Type the code “en” to confirm").fill("sr");
  await button(remove, "Delete permanently").click();
  await expect(remove.getByText("This is not the code of the language.")).toBeVisible();
  await remove.getByLabel("Type the code “en” to confirm").fill("en");
  await button(remove, "Delete permanently").click();
  await expect(boss.getByText("The language en is deleted.")).toBeVisible();
  await reload(boss);
  await expect(languageRow(boss, "Serbian")).toBeVisible();
  await expect(languageRow(boss, "en")).toBeHidden();
  await boss.context().close();
});

test("a writer sees no content types and no languages", async ({ page, api, tenant }) => {
  const writer = await createUser(api, tenant);
  await signIn(page, tenant, writer);
  await visit(page, `/t/${tenant.slug}`);
  const navigation = page.getByRole("navigation", { name: "Main" });
  await expect(navigation.getByRole("link", { name: "My profile" })).toBeVisible();
  await expect(navigation.getByRole("link", { name: "Content types" })).toBeHidden();
  await expect(navigation.getByRole("link", { name: "Languages" })).toBeHidden();

  for (const path of ["types", "types/new", "types/product", "languages"]) {
    await visit(page, `/t/${tenant.slug}/${path}`);
    await expect(heading(page, "Editors only")).toBeVisible();
    await expect(page.getByRole("main").getByRole("button")).toHaveCount(0);
  }
  const change = {
    type: { name: "product", label: "Product", kind: "CONTENT_TYPE_KIND_COLLECTION" },
  };
  expect(await refused(page.request, tenant, "SchemaService/PlanChange", { change })).toMatchObject(
    { code: "permission_denied" },
  );
});

test("the deployment admin limits the number of content types", async ({
  adminPage,
  page,
  api,
  tenant,
}) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  await createType(page.request, tenant, product);
  await visit(adminPage, `/admin/tenants/${tenant.slug}`);
  await input(adminPage, "Maximum number of content types").fill("1");
  await button(adminPage, "Save limits").click();
  await expect(adminPage.getByText("The limits are saved.")).toBeVisible();
  await reload(adminPage);
  await expect(input(adminPage, "Maximum number of content types")).toHaveValue("1");

  const types = `/t/${tenant.slug}/types`;
  await visit(page, types);
  await expect(button(page, "New content type")).toBeDisabled();
  await expect(button(page, "New content type")).toHaveAccessibleDescription(
    "This site has the maximum number of content types (1). Hidden types also count.",
  );
  // The server refuses the type also if the page is open already.
  await visit(page, `${types}/new`);
  await input(page, "Label").fill(`More ${unique()}`);
  await button(page, "Review changes").click();
  await expect(page.getByRole("alert")).toHaveText(
    "The limit of this site is reached. The deployment administrator can raise it.",
  );
  await expect(reviewDialog(page)).toBeHidden();
});
