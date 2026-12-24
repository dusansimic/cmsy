// Block types, blocks and the keyboard, for the tests of the page builder.
import { randomUUID } from "node:crypto";
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import {
  asTenant,
  type ContentType,
  createType,
  expect,
  getDraft,
  rpc,
  type Tenant,
  type Values,
} from "./fixtures.ts";

/** A field of a request. The server gives it an ID. */
export interface FieldSpec {
  name: string;
  label: string;
  [setting: string]: unknown;
}

export const blockType = (
  request: APIRequestContext,
  tenant: Tenant,
  name: string,
  label: string,
  fields: FieldSpec[],
  titleField = "",
) =>
  createType(request, tenant, {
    name,
    label,
    kind: "CONTENT_TYPE_KIND_BLOCK",
    titleField,
    fields,
  });

/** The settings of a blocks field that accepts the types. */
export const accepts = (...types: ContentType[]) => ({
  blocks: { blockTypeIds: types.map((type) => type.id) },
});

export const fieldId = (type: ContentType, name: string) => {
  const field = type.fields.find((item) => item.name === name);
  expect(field, `the field ${name} of ${type.name}`).toBeDefined();
  return field!.id;
};

export interface Block {
  id: string;
  type: string;
  data: Values;
}

/** A value of a blocks field as the server gives it. */
export const asList = (value: unknown): Block[] => (Array.isArray(value) ? value : []);

/** A block with values by the names of the fields. */
export const block = (
  type: ContentType,
  values: Values = {},
  id: string = randomUUID(),
): Block => ({
  id,
  type: type.id,
  data: Object.fromEntries(
    Object.entries(values).map(([name, value]) => [fieldId(type, name), value]),
  ),
});

/** The parts of a type that a change sends. The server keeps the others. */
export interface FullType extends ContentType {
  fields: (ContentType["fields"][number] & { label: string; [setting: string]: unknown })[];
  [setting: string]: unknown;
}

export async function getType(
  request: APIRequestContext,
  tenant: Tenant,
  id: string,
): Promise<FullType> {
  const { types } = await rpc<{ types: FullType[] }>(
    request,
    "SchemaService/ListContentTypes",
    {},
    asTenant(tenant),
  );
  return types.find((type) => type.id === id)!;
}

/**
 * Changes a type as it is now. "remove" deletes hidden fields permanently, and
 * needs the role of an admin. "confirm" are the names of other fields whose
 * data the change deletes.
 */
export async function changeType(
  request: APIRequestContext,
  tenant: Tenant,
  id: string,
  edit: (type: FullType) => void,
  remove: string[] = [],
  confirm: string[] = [],
) {
  const type = await getType(request, tenant, id);
  // A type without fields has no list.
  type.fields ??= [];
  const gone = type.fields.filter((field) => remove.includes(field.name));
  type.fields = type.fields.filter((field) => !remove.includes(field.name));
  edit(type);
  const change = { type, deleteFieldIds: gone.map((field) => field.id) };
  const { plan } = await rpc<{ plan: { hash: string } }>(
    request,
    "SchemaService/PlanChange",
    { change },
    asTenant(tenant),
  );
  await rpc(
    request,
    "SchemaService/ApplyChange",
    { change, planHash: plan.hash, confirmNames: [...remove, ...confirm] },
    asTenant(tenant),
  );
}

export const field = (type: FullType, name: string) =>
  type.fields.find((item) => item.name === name)!;

/**
 * Moves the focus to the element with Tab or Shift+Tab, as a user without a
 * mouse does. It fails if the keyboard cannot reach the element.
 */
export async function tabTo(page: Page, target: Locator, limit = 300) {
  await expect(target).toBeVisible();
  for (let presses = 0; presses < limit; presses++) {
    const where = await target.evaluate((element) => {
      const active = document.activeElement;
      if (element === active) {
        return "there";
      }
      if (!active || active === document.body) {
        return "after";
      }
      const position = active.compareDocumentPosition(element);
      return position & Node.DOCUMENT_POSITION_PRECEDING ? "before" : "after";
    });
    if (where === "there") {
      return;
    }
    await page.keyboard.press(where === "before" ? "Shift+Tab" : "Tab");
  }
  await expect(target).toBeFocused();
}

/**
 * Goes to the element with the keyboard and presses the key. A key press does not
 * wait for a disabled button, as a click does.
 */
export async function press(page: Page, target: Locator, key = "Enter") {
  await tabTo(page, target);
  await expect(target).toBeEnabled();
  await page.keyboard.press(key);
}

/** Chooses an item of an open menu with the arrow keys. */
export async function choose(page: Page, item: Locator) {
  await expect(item).toBeVisible();
  const last = await page.getByRole("menuitem").count();
  for (let presses = 0; presses < last; presses++) {
    if (await item.evaluate((element) => element === document.activeElement)) {
      break;
    }
    await page.keyboard.press("ArrowDown");
  }
  await expect(item).toBeFocused();
  await page.keyboard.press("Enter");
}

/** Goes to the input with the keyboard and types the text over its value. */
export async function write(page: Page, target: Locator, text: string) {
  await tabTo(page, target);
  await page.keyboard.press("ControlOrMeta+a");
  await page.keyboard.type(text);
}

export const button = (within: Page | Locator, name: string | RegExp) =>
  within.getByRole("button", { name, exact: typeof name === "string" });

export const textbox = (within: Page | Locator, label: string | RegExp) =>
  within.getByRole("textbox", { name: label, exact: typeof label === "string" });

/** The cards of the list of a blocks field. */
export const cards = (within: Page | Locator, label: string) =>
  within.getByRole("list", { name: label, exact: true }).locator(":scope > li");

/** The button that opens a card. */
export const toggle = (card: Locator) =>
  card.locator(":scope > div > button[data-focus^='toggle/']");

/** The texts of the heads of the cards, for the order of a list. */
export const heads = (within: Page | Locator, label: string) =>
  cards(within, label).locator(":scope > div > [data-focus^='toggle/']");

/** Opens all closed cards, also the ones inside. */
export async function openAll(page: Page) {
  await expect(page.locator("li [data-focus^='toggle/']").first()).toBeVisible();
  const closed = page.locator("li [data-focus^='toggle/'][aria-expanded='false']");
  while ((await closed.count()) > 0) {
    await closed.first().click();
  }
}

export interface Site {
  hero: ContentType;
  card: ContentType;
  section: ContentType;
  page: ContentType;
}

/**
 * The types of most tests, made with the rights of an editor. A page has Heroes
 * and Sections, and a Section has Cards. Each of them has a title.
 */
export async function site(
  request: APIRequestContext,
  tenant: Tenant,
  extra: { card?: FieldSpec[]; page?: FieldSpec[] } = {},
): Promise<Site> {
  const title = { name: "title", label: "Title", text: {} };
  const picture = { name: "picture", label: "Picture", media: { kinds: ["ASSET_KIND_IMAGE"] } };
  const hero = await blockType(request, tenant, "hero", "Hero", [title, picture], "title");
  const card = await blockType(
    request,
    tenant,
    "card",
    "Card",
    [title, ...(extra.card ?? [])],
    "title",
  );
  const section = await blockType(
    request,
    tenant,
    "section",
    "Section",
    [title, { name: "cards", label: "Cards", ...accepts(card) }],
    "title",
  );
  const page = await createType(request, tenant, {
    name: "page",
    label: "Page",
    titleField: "title",
    fields: [
      title,
      { name: "content", label: "Content", ...accepts(hero, section) },
      ...(extra.page ?? []),
    ],
  });
  return { hero, card, section, page };
}

/** The blocks of a field in the draft, as the server has them. */
export async function stored(
  request: APIRequestContext,
  tenant: Tenant,
  types: Site,
  id: string,
  locale = "",
): Promise<Block[]> {
  const draft = await getDraft(request, tenant, types.page, id);
  const values = locale ? draft.locales[locale] : draft.shared;
  return asList(values?.content);
}

/** The titles of blocks and of the blocks inside them, for short comparisons. */
export const outline = (types: Site, blocks: Block[]): unknown[] =>
  blocks.map((item) => {
    const type = [types.hero, types.card, types.section].find(({ id }) => id === item.type)!;
    const title = item.data[fieldId(type, "title")] ?? "";
    const inner = type.fields.find(({ name }) => name === "cards");
    return inner ? [title, outline(types, asList(item.data[inner.id]))] : title;
  });
