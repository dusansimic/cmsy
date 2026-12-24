import { clone, create } from "@bufbuild/protobuf";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { type Locator, userEvent } from "vitest/browser";
import { FieldErrorKind } from "@/gen/cmsy/v1/entries_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { BlocksSettingsSchema, ContentTypeKind, ContentTypeSchema } from "@/gen/cmsy/v1/schema_pb";
import { openPage, page as pageType, pageTypes, stored, typeIds } from "@/test/blocks";
import { entryError } from "@/test/entries";
import { asBlocks } from "./blocks";

beforeEach(() => {
  // The time also runs by itself, so that the checks of the page can wait.
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ["setTimeout", "clearTimeout"] });
  sessionStorage.clear();
});
afterEach(() => {
  vi.useRealTimers();
});

const pause = () => vi.advanceTimersByTimeAsync(1600);

const two = [
  stored("a", typeIds.hero, { heading: "Fresh bread" }),
  stored("b", typeIds.hero, { heading: "Opening hours" }),
];
const nested = [
  stored("s", typeIds.section, {
    title: "Offers",
    cards: [stored("c1", typeIds.card, { name: "Rye" }), stored("c2", typeIds.card)],
  }),
];

/** Presses Enter on a button, as with the keyboard only. */
async function press(button: Locator) {
  await expect.element(button).toBeVisible();
  const element = button.element();
  if (element instanceof HTMLElement) {
    element.focus();
  }
  await userEvent.keyboard("{Enter}");
}

describe("keyboard", () => {
  test("adds a block from the list of types and puts the focus in it", async () => {
    const { screen, saved } = openPage();
    const page = await screen;

    await expect.element(page.getByText("No blocks.")).toBeVisible();
    await press(page.getByRole("button", { name: "Add block: Content" }));
    const dialog = page.getByRole("dialog", { name: "Add a block" });
    // Hidden types are not there, and few types need no search.
    await expect
      .element(dialog.getByRole("button", { name: "Old banner" }))
      .not.toBeInTheDocument();
    await expect.element(dialog.getByRole("searchbox")).not.toBeInTheDocument();
    await press(dialog.getByRole("button", { name: "Hero" }));

    await expect.element(dialog).not.toBeInTheDocument();
    await expect.element(page.getByRole("textbox", { name: /Heading/ })).toHaveFocus();
    await expect.element(page.getByText("Hero added at position 1 of 1.")).toBeInTheDocument();
    await userEvent.keyboard("Fresh bread");
    await pause();

    await expect
      .poll(() => saved())
      .toMatchObject([{ type: typeIds.hero, data: { heading: "Fresh bread" } }]);
    expect(saved()[0]!.id).toMatch(/^[0-9a-f-]{36}$/);
    await expect
      .element(page.getByRole("button", { name: /^Hero Fresh bread/ }))
      .toHaveAttribute("aria-expanded", "true");
  });

  test("closing the list of types gives the focus back", async () => {
    const { screen } = openPage();
    const page = await screen;
    const add = page.getByRole("button", { name: "Add block: Content" });

    await press(add);
    await userEvent.keyboard("{Escape}");

    await expect.element(add).toHaveFocus();
  });

  test("moves a block and keeps the focus on the button", async () => {
    const { screen, saved } = openPage(two);
    const page = await screen;
    const down = page.getByRole("button", { name: "Move Hero 1 “Fresh bread” down" });

    await press(down);

    await expect
      .element(page.getByRole("button", { name: "Move Hero 2 “Fresh bread” down" }))
      .toHaveFocus();
    await expect
      .element(page.getByText("Hero “Fresh bread” moved to position 2 of 2."))
      .toBeInTheDocument();
    await pause();
    await expect.poll(() => saved().map((block) => block.id)).toEqual(["b", "a"]);

    // The last block cannot go down, and the button keeps the focus.
    await userEvent.keyboard("{Enter}");
    await pause();
    expect(saved().map((block) => block.id)).toEqual(["b", "a"]);
  });

  test("shows stored blocks closed, without their controls", async () => {
    const { screen } = openPage(two);
    const page = await screen;
    const head = page.getByRole("button", { name: /^Hero Fresh bread/ });

    await expect.element(head).toHaveAttribute("aria-expanded", "false");
    await expect.element(page.getByRole("textbox", { name: /Heading/ })).not.toBeInTheDocument();
    await press(head);
    await expect.element(page.getByRole("textbox", { name: /Heading/ })).toHaveValue("Fresh bread");
  });

  test("duplicates and removes with the menu", async () => {
    const { screen, saved } = openPage([stored("a", typeIds.hero, { heading: "Bread" })]);
    const page = await screen;

    await press(page.getByRole("button", { name: "More actions for Hero 1 “Bread”" }));
    await press(page.getByRole("menuitem", { name: "Duplicate" }));

    await expect.element(page.getByRole("textbox", { name: /Heading/ })).toHaveFocus();
    await expect
      .element(page.getByText("Hero “Bread” duplicated. The copy is at position 2 of 2."))
      .toBeInTheDocument();
    await pause();
    await expect.poll(() => saved().map((block) => block.data.heading)).toEqual(["Bread", "Bread"]);
    expect(saved()[1]!.id).not.toBe("a");

    // A block with content asks first.
    await press(page.getByRole("button", { name: "More actions for Hero 1 “Bread”" }));
    await press(page.getByRole("menuitem", { name: "Remove" }));
    const dialog = page.getByRole("alertdialog", { name: "Remove Hero “Bread”?" });
    await press(dialog.getByRole("button", { name: "Remove block" }));

    await expect.element(page.getByRole("button", { name: /^Hero Bread/ })).toHaveFocus();
    await expect
      .element(page.getByText("Hero “Bread” removed from position 1. Blocks left: 1."))
      .toBeInTheDocument();
    await pause();
    await expect.poll(() => saved().length).toBe(1);
  });

  test("removes an empty block at once, and goes to the button that adds", async () => {
    const { screen, saved } = openPage([stored("a", typeIds.hero)]);
    const page = await screen;

    await press(page.getByRole("button", { name: "More actions for Hero 1" }));
    await press(page.getByRole("menuitem", { name: "Remove" }));

    await expect.element(page.getByRole("button", { name: "Add block: Content" })).toHaveFocus();
    await expect.element(page.getByRole("alertdialog")).not.toBeInTheDocument();
    await pause();
    await expect.poll(() => saved()).toEqual([]);
  });

  test("adds above a block, and the only type at once inside a block", async () => {
    const { screen, saved } = openPage(nested);
    const page = await screen;

    await press(page.getByRole("button", { name: /^Section Offers/ }));
    await press(page.getByRole("button", { name: "Add block: Cards" }));
    // The field has one type, so there is no list.
    await expect.element(page.getByRole("dialog")).not.toBeInTheDocument();
    await expect.element(page.getByRole("textbox", { name: "Name" }).nth(1)).toHaveFocus();
    await userEvent.keyboard("Wheat");

    await press(page.getByRole("button", { name: "More actions for Card 1 “Rye”" }));
    await press(page.getByRole("menuitem", { name: "Add block above" }));
    await expect.element(page.getByRole("textbox", { name: "Name" }).nth(1)).toHaveFocus();
    await userEvent.keyboard("Spelt");
    await pause();

    await expect
      .poll(() => asBlocks(saved()[0]!.data.cards).map((item) => item.data.name))
      .toEqual(["Spelt", "Rye", undefined, "Wheat"]);
  });

  test("moves a block inside a block", async () => {
    const { screen, saved } = openPage(nested);
    const page = await screen;

    await press(page.getByRole("button", { name: /^Section Offers/ }));
    await press(page.getByRole("button", { name: "Move Card 1 “Rye” down" }));
    await pause();

    await expect
      .poll(() => asBlocks(saved()[0]!.data.cards).map((item) => item.id))
      .toEqual(["c2", "c1"]);
    await expect
      .element(page.getByRole("button", { name: "Move Card 2 “Rye” down" }))
      .toHaveFocus();
  });
});

test("shows a block of a hidden type, which can move and go", async () => {
  const { screen, saved } = openPage([stored("o", typeIds.old), stored("a", typeIds.hero)]);
  const page = await screen;

  await expect
    .element(page.getByText("This block type is hidden. The website does not show the block."))
    .toBeVisible();
  await expect
    .element(page.getByRole("button", { name: /^Old banner/, expanded: false }))
    .not.toBeInTheDocument();

  await press(page.getByRole("button", { name: "Move Old banner 1 down" }));
  await press(page.getByRole("button", { name: "More actions for Old banner 2" }));
  await expect
    .element(page.getByRole("menuitem", { name: "Duplicate" }))
    .toHaveAttribute("aria-disabled", "true");
  await press(page.getByRole("menuitem", { name: "Remove" }));
  const dialog = page.getByRole("alertdialog");
  await expect.element(dialog.getByText(/The content of the block is lost/)).toBeVisible();
  await press(dialog.getByRole("button", { name: "Remove block" }));
  await pause();

  await expect.poll(() => saved().map((block) => block.id)).toEqual(["a"]);
});

/** The block types, with a hidden field in some of them. */
const withHidden = (id: string, field: string) =>
  pageTypes.map((type) => {
    const next = clone(ContentTypeSchema, type);
    for (const item of next.id === id ? next.fields : []) {
      item.hidden ||= item.name === field;
    }
    return next;
  });

test("asks before it removes a stored block with hidden fields, and says so", async () => {
  const types = withHidden(typeIds.hero, "text");
  // No save ends, so the new block is not stored.
  const services = { saveEntry: () => new Promise<never>(() => {}) };
  const { screen } = openPage([stored("a", typeIds.hero)], services, {}, types);
  const page = await screen;

  // A new block has no hidden values.
  await press(page.getByRole("button", { name: "Add block: Content" }));
  await press(page.getByRole("dialog").getByRole("button", { name: "Hero" }));
  // The new block takes the focus, which would close the menu of its card.
  await expect.element(page.getByRole("textbox", { name: /Heading/ })).toHaveFocus();
  await press(page.getByRole("button", { name: "More actions for Hero 2" }));
  await press(page.getByRole("menuitem", { name: "Remove" }));
  await expect.element(page.getByRole("alertdialog")).not.toBeInTheDocument();
  await expect.element(page.getByRole("menu")).not.toBeInTheDocument();

  await press(page.getByRole("button", { name: "More actions for Hero 1" }));
  await press(page.getByRole("menuitem", { name: "Remove" }));
  const dialog = page.getByRole("alertdialog");
  await expect.element(dialog.getByText(/also the values of hidden fields/)).toBeVisible();
  await press(dialog.getByRole("button", { name: "Remove block" }));

  await expect.element(page.getByText("No blocks.")).toBeVisible();
});

test("says that the values of a hidden block are lost too", async () => {
  const { screen } = openPage([stored("o", typeIds.old)]);
  const page = await screen;

  await press(page.getByRole("button", { name: "More actions for Old banner 1" }));
  await press(page.getByRole("menuitem", { name: "Remove" }));

  await expect
    .element(page.getByRole("alertdialog").getByText(/also the hidden values/))
    .toBeVisible();
});

test("says that a copy has no hidden values, and leaves out hidden blocks", async () => {
  const types = withHidden(typeIds.card, "name");
  types.find((type) => type.id === typeIds.card)!.hidden = true;
  const { screen, saved } = openPage(nested, {}, {}, types);
  const page = await screen;

  await press(page.getByRole("button", { name: "More actions for Section 1 “Offers”" }));
  await press(page.getByRole("menuitem", { name: "Duplicate" }));

  await expect.element(page.getByText("Hidden values are not copied.")).toBeVisible();
  await pause();
  await expect.poll(() => saved().length).toBe(2);
  expect(saved()[1]!.data).toEqual({ title: "Offers" });
});

test("does not duplicate a block that would make too many blocks", async () => {
  const cards = Array.from({ length: 250 }, (_, i) => stored(`c${i}`, typeIds.card));
  const { screen, server } = openPage([stored("s", typeIds.section, { cards })]);
  const page = await screen;

  await press(page.getByRole("button", { name: "More actions for Section 1" }));
  await press(page.getByRole("menuitem", { name: "Duplicate" }));

  await expect
    .element(page.getByText("A field can have at most 500 blocks, also inside blocks."))
    .toBeVisible();
  await expect
    .element(page.getByRole("button", { name: "More actions for Section 2" }))
    .not.toBeInTheDocument();
  await pause();
  expect(server.saved).not.toHaveBeenCalled();
});

test("says the limit of a rich text in its size", async () => {
  const { screen } = openPage([stored("a", typeIds.hero, { heading: "Bread" })], {
    saveEntry: () => {
      throw entryError(ErrorReason.ENTRY_INVALID, [
        {
          fieldId: "text",
          blockId: "a",
          blocksFieldId: "content",
          kind: FieldErrorKind.TOO_LONG,
          limit: "500000",
        },
      ]);
    },
  });
  const page = await screen;

  await press(page.getByRole("button", { name: /^Hero Bread/ }));
  await page.getByRole("textbox", { name: "Text" }).click();
  await userEvent.keyboard("more");
  await pause();

  await expect
    .element(page.getByText("The text is larger than 500 kB. Make it shorter."))
    .toBeVisible();
});

test("explains a block that the field does not accept now", async () => {
  const { screen } = openPage([stored("c", typeIds.card, { name: "Rye" })]);
  const page = await screen;

  await expect.element(page.getByText(/does not accept this type of block now/)).toBeVisible();
});

test("goes from the publish dialog to a field inside a block inside a block", async () => {
  const { screen, server } = openPage(nested, {
    checkEntry: () => ({
      revision: 1n,
      errors: [
        {
          fieldId: "name",
          blockId: "c2",
          blocksFieldId: "content",
          kind: FieldErrorKind.REQUIRED,
        },
      ],
    }),
  });
  const page = await screen;
  expect(server.saved).not.toHaveBeenCalled();

  await page.getByRole("button", { name: "Publish" }).click();
  const dialog = page.getByRole("dialog", { name: "Publish" });
  await dialog
    .getByRole("button", { name: "Section “Offers”, Card 2, Name: Enter a value." })
    .click();

  const name = page.getByRole("textbox", { name: "Name" }).nth(1);
  await expect.element(name).toHaveFocus();
  await expect.element(name).toHaveAccessibleDescription("Enter a value.");
  await expect.element(page.getByText("1 error").first()).toBeVisible();

  // The error goes when the value changes.
  await userEvent.keyboard("Wheat");
  await expect.element(page.getByText("1 error")).not.toBeInTheDocument();
});

test("saves while blocks move, and keeps the text of an editor", async () => {
  const { screen, saved } = openPage(two);
  const page = await screen;

  await press(page.getByRole("button", { name: /^Hero Fresh bread/ }));
  const editor = page.getByRole("textbox", { name: "Text" });
  await editor.click();
  await userEvent.keyboard("From our oven");
  await press(page.getByRole("button", { name: "Move Hero 1 “Fresh bread” down" }));
  await editor.click();
  await userEvent.keyboard(" today");
  await pause();

  await expect.poll(() => saved().map((block) => block.id)).toEqual(["b", "a"]);
  await expect.element(editor).toHaveTextContent("From our oven today");
  expect(JSON.stringify(saved()[1]!.data.text)).toContain("From our oven today");
});

test("search in the list of types from eight types on", async () => {
  const many = Array.from({ length: 8 }, (_, i) =>
    create(ContentTypeSchema, {
      id: `0199c000-0000-7000-8000-000000000c0${i}`,
      name: `kind${i}`,
      label: `Kind ${i}`,
      kind: ContentTypeKind.BLOCK,
    }),
  );
  const wide = clone(ContentTypeSchema, pageType);
  wide.fields[1]!.settings = {
    case: "blocks",
    value: create(BlocksSettingsSchema, { blockTypeIds: many.map((type) => type.id) }),
  };
  const { screen } = openPage([], {}, {}, [wide, ...many]);
  const page = await screen;

  await page.getByRole("button", { name: "Add block: Content" }).click();
  await page.getByRole("searchbox", { name: "Search block types" }).fill("kind 5");

  await expect.element(page.getByRole("button", { name: "Kind 5" })).toBeVisible();
  await expect.element(page.getByRole("button", { name: "Kind 4" })).not.toBeInTheDocument();
});
