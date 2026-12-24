import { create } from "@bufbuild/protobuf";
import { expect, test, vi } from "vitest";
import {
  ChangeStepKind,
  ContentTypeKind,
  ContentTypeSchema,
  type PlanChangeRequest,
} from "@/gen/cmsy/v1/schema_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { card, hero, old, section } from "@/test/blocks";
import { list, member, product } from "@/test/content";
import { renderApp } from "@/test/render";

type Schema = NonNullable<NonNullable<Parameters<typeof renderApp>[0]>["schema"]>;

const blockTypes = [card, hero, old, section];
const all = [product, ...blockTypes];

function open(path: string, schema: Schema = {}, role: Role = Role.EDITOR) {
  return renderApp({
    ...member(role, path),
    schema: { listContentTypes: () => list(...all), ...schema },
  });
}

function planner() {
  const planned = vi.fn<(request: PlanChangeRequest) => void>();
  const schema: Schema = {
    planChange: (request) => {
      planned(request);
      return { plan: { hash: "h1", steps: [{ kind: ChangeStepKind.CREATE_TYPE }] } };
    },
  };
  return { planned, schema };
}

type Screen = Awaited<ReturnType<typeof open>>;

async function addField(screen: Screen, kind: RegExp, label: string) {
  await screen.getByRole("button", { name: "Add field" }).click();
  const dialog = screen.getByRole("dialog", { name: "Add field" });
  await dialog.getByRole("button", { name: kind }).click();
  await dialog.getByLabelText("Label", { exact: true }).fill(label);
  return dialog;
}

test("lists block types in their own part, with their own limit", async () => {
  const screen = await open("/t/bakery/types", {
    listContentTypes: () => ({ ...list(...all), maxTypes: 2, maxBlockTypes: 4 }),
  });
  const types = screen.getByRole("table", { name: "Content types" });
  const blocks = screen.getByRole("table", { name: "Block types" });

  await expect.element(blocks.getByRole("link", { name: "Hero" })).toBeVisible();
  await expect.element(types.getByRole("link", { name: "Hero" })).not.toBeInTheDocument();
  await expect
    .element(blocks.getByRole("row", { name: /Old banner/ }))
    .toMatchTextContent(/Hidden/);
  // Block types do not count for the limit of content types.
  await expect.element(screen.getByRole("link", { name: "New content type" })).toBeVisible();
  await expect
    .element(screen.getByRole("button", { name: "New block type" }))
    .toHaveAccessibleDescription(/maximum number of block types \(4\)/);
});

test("creates a block type without the settings of entries", async () => {
  const { planned, schema } = planner();
  const screen = await open("/t/bakery/types", schema);
  await screen.getByRole("link", { name: "New block type" }).click();

  await expect
    .element(screen.getByRole("heading", { level: 1 }))
    .toHaveTextContent("New block type");
  for (const name of ["Kind", "Preview address", "Public without a token"]) {
    await expect.element(screen.getByLabelText(name, { exact: true })).not.toBeInTheDocument();
  }
  // Nothing is typed, so leaving does not ask.
  await screen.getByRole("link", { name: "All content types" }).click();
  await expect.element(screen.getByRole("alertdialog")).not.toBeInTheDocument();
  await screen.getByRole("link", { name: "New block type" }).click();

  await screen.getByLabelText("Label", { exact: true }).fill("Quote");
  await screen.getByRole("button", { name: "Add field" }).click();
  const chooser = screen.getByRole("dialog", { name: "Add field" });
  await expect.element(chooser.getByRole("button", { name: "Text", exact: true })).toBeVisible();
  await expect.element(chooser.getByRole("button", { name: "Slug" })).not.toBeInTheDocument();
  await chooser.getByRole("button", { name: "Text", exact: true }).click();
  await chooser.getByLabelText("Label", { exact: true }).fill("Words");
  await expect.element(chooser.getByLabelText("Translated")).not.toBeInTheDocument();
  await expect.element(chooser.getByLabelText("Unique")).not.toBeInTheDocument();
  await chooser.getByRole("button", { name: "Add field" }).click();

  await screen.getByRole("button", { name: "Review changes" }).click();
  await expect.element(screen.getByText("Create the block type.")).toBeVisible();
  expect(planned.mock.calls[0]![0].change?.type).toMatchObject({
    kind: ContentTypeKind.BLOCK,
    name: "quote",
    previewUrl: "",
    public: false,
  });
});

test("adds a blocks field to a content type, translated at first", async () => {
  const { planned, schema } = planner();
  const screen = await open("/t/bakery/types/product", schema);

  const dialog = await addField(screen, /^Blocks$/, "Content");
  await expect.element(dialog.getByLabelText("Translated")).toBeChecked();
  const accepted = dialog.getByRole("group", { name: "Accepted block types" });
  await expect.element(accepted.getByRole("checkbox", { name: "Old banner Hidden" })).toBeVisible();
  await dialog.getByRole("button", { name: "Add field" }).click();
  await expect.element(accepted.getByText("Select one or more block types.")).toBeVisible();
  await accepted.getByRole("checkbox", { name: "Section" }).click();
  await accepted.getByRole("checkbox", { name: "Hero" }).click();
  await dialog.getByRole("button", { name: "Add field" }).click();

  await screen.getByRole("button", { name: "Review changes" }).click();
  await expect.poll(() => planned.mock.calls.length).toBe(1);
  expect(planned.mock.calls[0]![0].change?.type?.fields.at(-1)).toMatchObject({
    name: "content",
    translated: true,
    settings: { case: "blocks", value: { blockTypeIds: [hero.id, section.id] } },
  });
});

test("offers a block type only the types that keep one level", async () => {
  const screen = await open("/t/bakery/types/hero");

  const dialog = await addField(screen, /^Blocks$/, "Inner");
  const accepted = dialog.getByRole("group", { name: "Accepted block types" });
  await expect.element(accepted.getByRole("checkbox", { name: "Card" })).toBeVisible();
  // Not the type itself, and no type with a blocks field.
  for (const name of ["Hero", "Section"]) {
    await expect.element(accepted.getByRole("checkbox", { name })).not.toBeInTheDocument();
  }
  await expect.element(accepted).toHaveAccessibleDescription(/only one level inside a block/);
  await expect.element(dialog.getByLabelText("Translated")).not.toBeInTheDocument();
});

test("gives no blocks field to a block type that another block type accepts", async () => {
  const screen = await open("/t/bakery/types/card");

  await screen.getByRole("button", { name: "Add field" }).click();
  const dialog = screen.getByRole("dialog", { name: "Add field" });
  const blocks = dialog.getByRole("button", { name: "Blocks" });

  await expect.element(blocks).toHaveAttribute("aria-disabled", "true");
  await expect.element(blocks).toHaveAccessibleDescription(/another block type accepts this one/);
  await blocks.click({ force: true });
  await expect.element(dialog.getByLabelText("Label", { exact: true })).not.toBeInTheDocument();
});

test.each([
  {
    plan: { entryCount: 3n },
    text: /3 entries have a block of this type/,
  },
  {
    plan: {
      usedBy: [
        { typeName: "product", typeLabel: "Product", fieldName: "c", fieldLabel: "Content" },
      ],
    },
    text: /these fields accept it/,
  },
])("does not delete a block type that is used", async ({ plan, text }) => {
  const hidden = create(ContentTypeSchema, { ...old });
  const screen = await open(
    "/t/bakery/types/old",
    { listContentTypes: () => list(product, hidden), planTypeDeletion: () => plan },
    Role.ADMIN,
  );

  await screen.getByRole("button", { name: "Delete permanently" }).click();

  const dialog = screen.getByRole("dialog", { name: "Delete Old banner permanently?" });
  await expect.element(dialog.getByText(text)).toBeVisible();
  await expect
    .element(dialog.getByRole("button", { name: "Delete permanently" }))
    .not.toBeInTheDocument();
});
