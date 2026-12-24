// The problems of publishing in nested blocks: the text names the block, and
// the link opens the blocks and goes to the control.
import type { Locator } from "@playwright/test";
import { accepts, block, blockType, button, cards, changeType, field, toggle } from "../blocks.ts";
import {
  createEntry,
  createType,
  createUser,
  expect,
  expectSaved,
  signIn,
  test,
  visit,
} from "../fixtures.ts";

/** The focus is on a control inside the element, and it can be seen. */
async function focusIn(control: Locator) {
  await expect(control.locator(":focus")).toHaveCount(1);
  await expect(control.locator(":focus")).toBeInViewport();
}

test("a problem in a nested block leads to its control", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const request = page.request;
  const title = { name: "title", label: "Title", required: true, text: {} };
  const card = await blockType(
    request,
    tenant,
    "card",
    "Card",
    [
      title,
      { name: "body", label: "Body", required: true, richText: {} },
      { name: "picture", label: "Picture", required: true, media: {} },
      { name: "link", label: "Link", text: { format: "TEXT_FORMAT_URL" } },
    ],
    "title",
  );
  const section = await blockType(
    request,
    tenant,
    "section",
    "Section",
    [
      { name: "heading", label: "Heading", text: {} },
      { name: "cards", label: "Cards", required: true, ...accepts(card) },
    ],
    "heading",
  );
  const type = await createType(request, tenant, {
    name: "page",
    label: "Page",
    fields: [{ name: "content", label: "Content", required: true, ...accepts(section) }],
  });
  const entry = await createEntry(request, tenant, type, {
    content: [
      block(section, {
        heading: "Full",
        cards: [
          block(card, {
            title: "Done",
            body: {
              type: "doc",
              content: [{ type: "paragraph", content: [{ type: "text", text: "Text" }] }],
            },
          }),
          block(card, { link: "not an address" }),
        ],
      }),
      block(section, { heading: "Empty" }),
    ],
  });
  const address = `/t/${tenant.slug}/content/page/${entry.id}`;
  await visit(page, address);
  const top = cards(page, "Content");
  await expect(top).toHaveCount(2);

  const dialog = page.getByRole("dialog", { name: "Publish" });
  const problem = async (text: string) => {
    // All blocks are closed again.
    await visit(page, address);
    await expect(toggle(top.nth(0))).toHaveAttribute("aria-expanded", "false");
    await button(page, "Publish").click();
    await button(dialog, text).click();
    await expect(dialog).toBeHidden();
  };
  const first = () => cards(top.nth(0), "Cards");

  await visit(page, address);
  await button(page, "Publish").click();
  await expect(dialog.getByRole("listitem")).toHaveText([
    "Section 1 “Full”, Card 1 “Done”, Picture: Enter a value.",
    "Section 1 “Full”, Card 2, Title: Enter a value.",
    "Section 1 “Full”, Card 2, Body: Enter a value.",
    "Section 1 “Full”, Card 2, Picture: Enter a value.",
    "Section 1 “Full”, Card 2, Link: Enter an address that starts with https:// or http://.",
    "Section 2 “Empty”, Cards: Add a block.",
  ]);
  await expect(button(dialog, "Publish")).toHaveAttribute("aria-disabled", "true");

  await problem("Section 1 “Full”, Card 2, Title: Enter a value.");
  const second = () => first().nth(1);
  await expect(second().getByRole("textbox", { name: "Title" })).toBeFocused();
  await expect(second().getByRole("textbox", { name: "Title" })).toHaveAccessibleDescription(
    "Enter a value.",
  );
  // The heads tell how many problems are inside.
  await expect(top.nth(0).locator(":scope > div").first()).toContainText("5 errors");
  await expect(top.nth(1).locator(":scope > div").first()).toContainText("1 error");

  await problem("Section 1 “Full”, Card 2, Body: Enter a value.");
  await expect(second().getByRole("textbox", { name: "Body" })).toBeFocused();

  await problem("Section 1 “Full”, Card 1 “Done”, Picture: Enter a value.");
  await focusIn(first().nth(0).locator("[data-field='media']"));

  await problem("Section 2 “Empty”, Cards: Add a block.");
  await focusIn(top.nth(1).locator("[data-field='blocks']"));

  await problem(
    "Section 1 “Full”, Card 2, Link: Enter an address that starts with https:// or http://.",
  );
  await expect(second().getByRole("textbox", { name: "Link" })).toBeFocused();
  // A corrected value has no error any more, and the count goes down.
  await second().getByRole("textbox", { name: "Link" }).fill("https://example.com");
  await expect(top.nth(0).locator(":scope > div").first()).toContainText("4 errors");
  await expectSaved(page);

  // A block of a type that its field does not accept: the link goes to the block.
  const other = await blockType(request, tenant, "other", "Other", [
    { name: "text", label: "Text", text: {} },
  ]);
  await changeType(request, tenant, type.id, (value) => {
    field(value, "content").blocks = { blockTypeIds: [other.id] };
  });
  await problem(
    "Section 1 “Full”: This field does not accept this type of block. Remove the block.",
  );
  await expect(toggle(top.nth(0))).toBeFocused();
});
