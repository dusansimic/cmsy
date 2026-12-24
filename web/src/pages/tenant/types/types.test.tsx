import { clone, create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, test, vi } from "vitest";
import { userEvent } from "vitest/browser";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { AssetKind } from "@/gen/cmsy/v1/media_pb";
import {
  type ApplyChangeRequest,
  ChangeProblemKind,
  ChangeStepKind,
  ContentTypeKind,
  ContentTypeSchema,
  FieldSchema,
  type PlanChangeRequest,
  TextFormat,
} from "@/gen/cmsy/v1/schema_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { list, member, product } from "@/test/content";
import { reasonError } from "@/test/fixtures";
import { renderApp } from "@/test/render";

type Services = NonNullable<Parameters<typeof renderApp>[0]>;
type Schema = NonNullable<Services["schema"]>;
type Screen = Awaited<ReturnType<typeof renderApp>>;

const editor = (path: string) => member(Role.EDITOR, path);
const admin = (path: string) => member(Role.ADMIN, path);
const edit = "/t/bakery/types/product";

function open(options: Services, schema: Schema) {
  return renderApp({ ...options, schema: { listContentTypes: () => list(product), ...schema } });
}

/** A server that answers each plan with these steps, and keeps the requests. */
function planner(plan: Parameters<typeof planResponse>[0] = {}) {
  const planned = vi.fn<(request: PlanChangeRequest) => void>();
  const applied = vi.fn<(request: ApplyChangeRequest) => void>();
  const schema: Schema = {
    planChange: (request) => {
      planned(request);
      return planResponse(plan);
    },
    applyChange: (request) => {
      applied(request);
      return { type: request.change?.type };
    },
  };
  return { planned, applied, schema };
}

const planResponse = (plan: {
  steps?: { kind: ChangeStepKind; [key: string]: unknown }[];
  problems?: { kind: ChangeProblemKind; [key: string]: unknown }[];
}) => ({ plan: { hash: "h1", ...plan } });

const review = (screen: Screen) => screen.getByRole("button", { name: "Review changes" }).click();
const reviewDialog = (screen: Screen) => screen.getByRole("dialog", { name: "Review changes" });
const fieldNames = (screen: Screen) =>
  Array.from(
    screen.getByRole("list", { name: "Fields" }).element().querySelectorAll("code"),
    (code) => code.textContent,
  );

async function addField(screen: Screen, kind: RegExp, label: string) {
  await screen.getByRole("button", { name: "Add field" }).click();
  const dialog = screen.getByRole("dialog", { name: "Add field" });
  await dialog.getByRole("button", { name: kind }).click();
  await expect.element(dialog.getByLabelText("Label", { exact: true })).toHaveFocus();
  await dialog.getByLabelText("Label", { exact: true }).fill(label);
  return dialog;
}

test("lists the types, also the hidden ones", async () => {
  const hidden = create(ContentTypeSchema, {
    id: "2",
    name: "settings",
    label: "Settings",
    kind: ContentTypeKind.SINGLE,
    hidden: true,
    public: true,
  });
  const screen = await open(editor("/t/bakery/types"), {
    listContentTypes: () => list(product, hidden),
  });
  const table = screen.getByRole("table", { name: "Content types" });

  await expect
    .element(table.getByRole("link", { name: "Product" }))
    .toHaveAttribute("href", "/t/bakery/types/product");
  await expect
    .element(table.getByRole("row", { name: /Settings/ }))
    .toMatchTextContent(/settings.*Single entry.*0.*Hidden.*Public/);
  await expect
    .element(screen.getByRole("link", { name: "New content type" }))
    .toHaveAttribute("href", "/t/bakery/types/new");
});

test("shows the empty state and the limit of types", async () => {
  const screen = await open(editor("/t/bakery/types"), {
    listContentTypes: () => ({ types: [], maxTypes: 30, maxFields: 100 }),
  });
  await expect.element(screen.getByText("No content types")).toBeVisible();

  const full = await open(editor("/t/bakery/types"), {
    listContentTypes: () => ({ types: [product], maxTypes: 1, maxFields: 100 }),
  });
  await expect
    .element(full.getByRole("button", { name: "New content type" }))
    .toHaveAccessibleDescription(/maximum number of content types \(1\)/);
});

test("gives writers no access to content types and languages", async () => {
  const screen = await open(member(Role.WRITER, "/t/bakery/types"), {});

  await expect.element(screen.getByRole("heading", { name: "Editors only" })).toBeVisible();
  await expect.element(screen.getByRole("link", { name: "Content types" })).not.toBeInTheDocument();
  await expect.element(screen.getByRole("link", { name: "Languages" })).not.toBeInTheDocument();
});

test("creates a type with fields", async () => {
  const { planned, applied, schema } = planner({
    steps: [{ kind: ChangeStepKind.CREATE_TYPE }],
  });
  let types = [product];
  const screen = await open(editor("/t/bakery/types/new"), {
    ...schema,
    listContentTypes: () => list(...types),
    applyChange: (request) => {
      applied(request);
      const type = Object.assign(clone(ContentTypeSchema, request.change!.type!), {
        id: "new",
        revision: 1n,
      });
      types = [product, type];
      return { type };
    },
  });

  await review(screen);
  const label = screen.getByLabelText("Label", { exact: true });
  await expect.element(label).toHaveAccessibleDescription("Enter a value.");
  await expect.element(label).toHaveFocus();
  expect(planned).not.toHaveBeenCalled();

  await label.fill("Product page");
  const name = screen.getByLabelText("API name");
  await expect.element(name).toHaveValue("product_page");
  await screen
    .getByLabelText("Kind")
    .selectOptions("Single entry: exactly one, for example site settings");
  await expect.element(screen.getByLabelText("Public without a token")).toBeDisabled();
  await name.fill("product");
  await expect.element(name).toHaveAccessibleDescription(/The name “product” is used already\./);
  await name.fill("new");
  await expect.element(name).toHaveAccessibleDescription(/cmsy uses the name “new” itself/);
  await name.fill("home");

  const dialog = await addField(screen, /^Text$/, "Main title");
  await expect.element(dialog.getByLabelText("API name")).toHaveValue("main_title");
  await dialog.getByRole("button", { name: "Add field" }).click();
  await expect.element(screen.getByRole("button", { name: "Add field" })).toHaveFocus();
  await screen.getByLabelText("Title field").selectOptions("Main title");

  const slug = await addField(screen, /^Slug$/, "Address");
  await slug.getByLabelText("Made from").selectOptions("Main title");
  await slug.getByRole("button", { name: "Add field" }).click();

  const relation = await addField(screen, /^Relation$/, "Best product");
  await expect
    .element(relation.getByLabelText("Target content type"))
    .toHaveAccessibleDescription(/A new type cannot link to itself\./);
  await relation.getByRole("button", { name: "Add field" }).click();
  await expect
    .element(relation.getByLabelText("Target content type"))
    .toHaveAccessibleDescription(/Enter a value\./);
  await relation.getByLabelText("Target content type").selectOptions("Product");
  await relation.getByRole("button", { name: "Add field" }).click();

  await review(screen);
  await reviewDialog(screen).getByRole("button", { name: "Apply changes" }).click();

  await expect.element(screen.getByText("The content type Product page is created.")).toBeVisible();
  await expect.poll(() => screen.router.state.location.pathname).toBe("/t/bakery/types/home");
  await expect.element(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Product page");
  await expect.element(screen.getByRole("alertdialog")).not.toBeInTheDocument();

  expect(applied).toHaveBeenCalledOnce();
  const request = applied.mock.calls[0]![0];
  expect(request.planHash).toBe("h1");
  expect(request.change?.type).toMatchObject({
    id: "",
    name: "home",
    label: "Product page",
    kind: ContentTypeKind.SINGLE,
    titleField: "main_title",
    revision: 0n,
    fields: [
      { id: "", name: "main_title", settings: { case: "text" } },
      { name: "address", settings: { case: "slug", value: { sourceField: "main_title" } } },
      {
        name: "best_product",
        settings: { case: "relation", value: { targetTypeId: product.id, multiple: false } },
      },
    ],
  });
});

/** Adds a field to the saved type and gives the field of the plan request. */
async function addAndPlan(
  kind: RegExp,
  fill: (dialog: ReturnType<Screen["getByRole"]>) => Promise<void>,
) {
  const { planned, schema } = planner();
  const screen = await open(editor(edit), schema);
  const dialog = await addField(screen, kind, "Extra");
  await fill(dialog);
  await dialog.getByRole("button", { name: "Add field" }).click();
  await expect.element(dialog).not.toBeInTheDocument();
  await review(screen);
  await expect.poll(() => planned.mock.calls.length).toBe(1);
  return planned.mock.calls[0]![0].change?.type?.fields.at(-1);
}

describe("the settings of each field kind", () => {
  test("text", async () => {
    const field = await addAndPlan(/^Text$/, async (dialog) => {
      const max = dialog.getByLabelText("Maximum length");
      await max.fill("501");
      await dialog.getByRole("button", { name: "Add field" }).click();
      await expect.element(max).toHaveAccessibleDescription(/from 1 to 500/);
      await max.fill("20");
      await dialog.getByLabelText("Pattern").fill("[a-z]+");
      await dialog.getByLabelText("Format").selectOptions("Email address");
      await dialog.getByLabelText("Unique").click();
      await dialog.getByLabelText("Required").click();
      await dialog.getByLabelText("Translated").click();
      await dialog.getByLabelText("Help text").fill("Short text");
    });

    expect(field).toMatchObject({
      name: "extra",
      help: "Short text",
      required: true,
      translated: true,
      settings: {
        case: "text",
        value: { maxLength: 20, pattern: "[a-z]+", format: TextFormat.EMAIL, unique: true },
      },
    });
  });

  test("long text", async () => {
    const field = await addAndPlan(/^Long text$/, async (dialog) => {
      await dialog.getByLabelText("Maximum length").fill("2000");
    });

    expect(field?.settings).toMatchObject({ case: "longText", value: { maxLength: 2000 } });
  });

  test("integer", async () => {
    const field = await addAndPlan(/^Integer$/, async (dialog) => {
      await dialog.getByLabelText("Minimum").fill("1.5");
      await dialog.getByLabelText("Maximum").fill("2");
      await dialog.getByRole("button", { name: "Add field" }).click();
      await expect
        .element(dialog.getByLabelText("Minimum"))
        .toHaveAccessibleDescription(/Enter a whole number\./);
      await dialog.getByLabelText("Minimum").fill("9007199254740993");
      await dialog.getByRole("button", { name: "Add field" }).click();
      await expect
        .element(dialog.getByLabelText("Maximum"))
        .toHaveAccessibleDescription(/smaller than the minimum/);
      await dialog.getByLabelText("Maximum").fill("9223372036854775807");
    });

    expect(field?.settings.value).toMatchObject({
      min: 9007199254740993n,
      max: 9223372036854775807n,
    });
  });

  test("decimal", async () => {
    const field = await addAndPlan(/^Decimal number$/, async (dialog) => {
      await dialog.getByLabelText("Minimum").fill("0.05");
      await dialog.getByLabelText("Maximum").fill("1,5");
      await dialog.getByRole("button", { name: "Add field" }).click();
      await expect
        .element(dialog.getByLabelText("Maximum"))
        .toHaveAccessibleDescription(/for example 12\.5/);
      await dialog.getByLabelText("Maximum").fill("");
    });

    expect(field?.settings).toMatchObject({ case: "decimal", value: { min: "0.05", max: "" } });
  });

  test("select", async () => {
    const field = await addAndPlan(/^Select$/, async (dialog) => {
      await dialog.getByLabelText("Value 1").fill("red");
      await dialog.getByLabelText("Label 1").fill("Red");
      await dialog.getByRole("button", { name: "Add option" }).click();
      await dialog.getByLabelText("Value 2").fill("red");
      await dialog.getByLabelText("Label 2").fill("Blue");
      await dialog.getByRole("button", { name: "Add field" }).click();
      await expect
        .element(dialog.getByLabelText("Value 2"))
        .toHaveAccessibleDescription("Another option has this value.");
      await dialog.getByLabelText("Value 2").fill("blue");
      await dialog.getByRole("button", { name: "Add option" }).click();
      await dialog.getByRole("button", { name: "Remove option 3" }).click();
      await dialog.getByLabelText("More than one option").click();
    });

    expect(field?.settings).toMatchObject({
      case: "select",
      value: {
        options: [
          { value: "red", label: "Red" },
          { value: "blue", label: "Blue" },
        ],
        multiple: true,
      },
    });
  });

  test("media with accepted kinds, and a saved one keeps one or many", async () => {
    const { planned, schema } = planner();
    const saved = clone(ContentTypeSchema, product);
    saved.fields.push(
      create(FieldSchema, {
        id: "f4",
        name: "photo",
        label: "Photo",
        settings: { case: "media", value: { kinds: [AssetKind.IMAGE] } },
      }),
    );
    const screen = await open(editor(edit), { ...schema, listContentTypes: () => list(saved) });

    await screen.getByRole("button", { name: "Edit Photo" }).click();
    const old = screen.getByRole("dialog");
    await expect.element(old.getByLabelText("More than one file")).toBeDisabled();
    await expect.element(old.getByLabelText("Pictures")).toBeChecked();
    await old.getByLabelText("Videos").click();
    await old.getByRole("button", { name: "Update field" }).click();

    const dialog = await addField(screen, /^Media$/, "Downloads");
    await dialog.getByLabelText("More than one file").click();
    await dialog.getByLabelText("Other files").click();
    await dialog.getByRole("button", { name: "Add field" }).click();
    await review(screen);

    await expect.poll(() => planned.mock.calls.length).toBe(1);
    expect(planned.mock.calls[0]![0].change?.type?.fields.slice(3)).toMatchObject([
      {
        id: "f4",
        settings: {
          case: "media",
          value: { multiple: false, kinds: [AssetKind.IMAGE, AssetKind.VIDEO] },
        },
      },
      {
        name: "downloads",
        settings: { case: "media", value: { multiple: true, kinds: [AssetKind.FILE] } },
      },
    ]);
  });

  test("relation to the own type", async () => {
    const field = await addAndPlan(/^Relation$/, async (dialog) => {
      await dialog.getByLabelText("Target content type").selectOptions("Product");
      await dialog.getByLabelText("More than one entry").click();
    });

    expect(field?.settings).toMatchObject({
      case: "relation",
      value: { targetTypeId: product.id, multiple: true },
    });
  });

  test.each([
    [/^Rich text$/, "richText"],
    [/^Yes or no$/, "boolean"],
    [/^Date$/, "date"],
    [/^Date and time$/, "dateTime"],
  ] as const)("%s has no settings", async (kind, expected) => {
    const field = await addAndPlan(kind, async () => {});

    expect(field?.settings.case).toBe(expected);
  });
});

test("changes a saved field only in a safe way, and warns about a new name", async () => {
  const { planned, schema } = planner();
  const screen = await open(editor(edit), schema);

  await screen.getByRole("button", { name: "Edit Stock" }).click();
  const dialog = screen.getByRole("dialog", { name: "Edit field Stock" });
  const kind = dialog.getByLabelText("Kind");
  expect(kind.element().textContent).toBe("IntegerDecimal number");
  await kind.selectOptions("Decimal number");
  await dialog.getByLabelText("Minimum").fill("0.5");
  await expect.element(dialog.getByText("The API name changes")).not.toBeInTheDocument();
  await dialog.getByLabelText("API name").fill("title");
  await dialog.getByRole("button", { name: "Update field" }).click();
  await expect
    .element(dialog.getByLabelText("API name"))
    .toHaveAccessibleDescription(/Another field has this name\./);
  await dialog.getByLabelText("API name").fill("status");
  await dialog.getByRole("button", { name: "Update field" }).click();
  await expect
    .element(dialog.getByLabelText("API name"))
    .toHaveAccessibleDescription(/cmsy uses the name “status” itself/);
  await dialog.getByLabelText("API name").fill("amount");
  await expect
    .element(dialog.getByRole("alert"))
    .toMatchTextContent("the old name “stock” in the content API stop getting the data");
  await dialog.getByRole("button", { name: "Update field" }).click();

  await expect.element(screen.getByRole("button", { name: "Edit Stock" })).toHaveFocus();
  await expect.element(screen.getByText("Changed", { exact: true })).toBeVisible();
  await screen.getByLabelText("API name").fill("goods");
  await expect
    .element(screen.getByText(/the old name “product” in the content API stop/))
    .toBeVisible();

  await review(screen);
  await expect.element(reviewDialog(screen)).toBeVisible();
  expect(planned.mock.calls[0]![0].change?.type).toMatchObject({
    id: product.id,
    name: "goods",
    revision: 3n,
    fields: [
      { id: "f1" },
      { id: "f2", name: "amount", settings: { case: "decimal", value: { min: "0.5" } } },
      { id: "f3", hidden: true },
    ],
  });
});

test("moves fields with the keyboard and keeps the focus", async () => {
  const screen = await open(editor(edit), {});
  const down = screen.getByRole("button", { name: "Move Title down" });

  await expect.element(screen.getByRole("button", { name: "Move Title up" })).toBeVisible();
  down.element().focus();
  await userEvent.keyboard("{Enter}");

  expect(fieldNames(screen)).toEqual(["stock", "title", "old"]);
  await expect.element(down).toHaveFocus();
  await expect.element(screen.getByText("Title moved to position 2 of 3.")).toBeInTheDocument();

  await userEvent.keyboard("{Enter}");
  expect(fieldNames(screen)).toEqual(["stock", "old", "title"]);
  // At the end, the button keeps the focus and does nothing.
  await expect.element(down).toHaveFocus();
  await expect.element(down).toHaveAttribute("aria-disabled", "true");
  await userEvent.keyboard("{Enter}");
  expect(fieldNames(screen)).toEqual(["stock", "old", "title"]);

  const up = screen.getByRole("button", { name: "Move Title up" });
  up.element().focus();
  await userEvent.keyboard("{Enter}");
  await userEvent.keyboard("{Enter}");
  expect(fieldNames(screen)).toEqual(["title", "stock", "old"]);
  await expect.element(up).toHaveFocus();
});

test("lets only an admin mark a hidden field for deletion", async () => {
  const asEditor = await open(editor(edit), {});
  await expect.element(asEditor.getByRole("button", { name: "Show Old" })).toBeVisible();
  await expect
    .element(asEditor.getByRole("button", { name: "Delete permanently: Old" }))
    .not.toBeInTheDocument();
  await asEditor.unmount();

  const { planned, schema } = planner();
  const screen = await open(admin(edit), schema);
  // A field that is hidden only in this page is not yet hidden on the server.
  await screen.getByRole("button", { name: "Hide Title" }).click();
  await expect
    .element(screen.getByRole("button", { name: "Delete permanently: Title" }))
    .not.toBeInTheDocument();
  await expect.element(screen.getByText(/Apply the changes first\./)).toBeVisible();

  await screen.getByRole("button", { name: "Delete permanently: Old" }).click();
  await expect.element(screen.getByText("Will be deleted")).toBeVisible();
  const undo = screen.getByRole("button", { name: "Undo delete of Old" });
  await expect.element(undo).toHaveFocus();
  await undo.click();
  await expect
    .element(screen.getByRole("button", { name: "Delete permanently: Old" }))
    .toHaveFocus();
  await screen.getByRole("button", { name: "Delete permanently: Old" }).click();
  await review(screen);

  await expect.poll(() => planned.mock.calls.length).toBe(1);
  const change = planned.mock.calls[0]![0].change;
  expect(change?.deleteFieldIds).toEqual(["f3"]);
  expect(change?.type?.fields.map((field) => field.name)).toEqual(["title", "stock"]);
});

describe("review", () => {
  const deleting = {
    steps: [
      {
        kind: ChangeStepKind.DELETE_FIELD,
        fieldName: "old",
        affectedEntries: 4n,
        deletesData: true,
        needsAdmin: true,
      },
    ],
  };

  test("needs the typed name before it deletes data", async () => {
    const { applied, schema } = planner(deleting);
    const screen = await open(admin(edit), schema);
    await screen.getByRole("button", { name: "Delete permanently: Old" }).click();
    await review(screen);
    const dialog = reviewDialog(screen);
    await expect
      .element(dialog.getByRole("listitem"))
      .toMatchTextContent(
        "Delete the field “old” and its data permanently. 4 entries are affected.",
      );
    await expect.element(dialog.getByText("Deletes data")).toBeVisible();
    await expect.element(dialog.getByText("Needs an administrator")).toBeVisible();

    const confirm = dialog.getByLabelText("Type “old” to confirm");
    await confirm.fill("olde");
    await dialog.getByRole("button", { name: "Apply changes" }).click();
    await expect.element(confirm).toHaveAccessibleDescription("This is not the name.");
    await expect.element(confirm).toHaveFocus();
    expect(applied).not.toHaveBeenCalled();

    await confirm.fill("old");
    await dialog.getByRole("button", { name: "Apply changes" }).click();
    await expect.element(screen.getByText("The content type Product is saved.")).toBeVisible();
    expect(applied.mock.calls[0]![0].confirmNames).toEqual(["old"]);
    expect(applied.mock.calls[0]![0].change?.deleteFieldIds).toEqual(["f3"]);
  });

  test("tells an editor to ask an admin", async () => {
    const { applied, schema } = planner(deleting);
    const screen = await open(editor(edit), schema);
    await screen.getByLabelText("Hidden").click();
    await review(screen);
    const dialog = reviewDialog(screen);
    const apply = dialog.getByRole("button", { name: "Apply changes" });

    await expect.element(apply).toHaveAccessibleDescription(/Ask an administrator of this site\./);
    await expect.element(apply).toHaveAttribute("aria-disabled", "true");
    await expect.element(dialog.getByRole("textbox")).not.toBeInTheDocument();
    await apply.click({ force: true });
    expect(applied).not.toHaveBeenCalled();
  });

  test("shows the entries with problems and blocks the change", async () => {
    const { schema } = planner({
      steps: [{ kind: ChangeStepKind.MAKE_REQUIRED, fieldName: "stock" }],
      problems: [
        {
          kind: ChangeProblemKind.MISSING_VALUES,
          fieldName: "stock",
          entryCount: 25n,
          entries: [
            { id: "e1", title: "Rye bread", locale: "de" },
            { id: "e2", title: "", locale: "" },
          ],
        },
      ],
    });
    const screen = await open(admin(edit), schema);
    await screen.getByLabelText("Hidden").click();
    await review(screen);
    const dialog = reviewDialog(screen);

    await expect
      .element(dialog.getByText(/25 published entries have no value .* “stock”/))
      .toBeVisible();
    await expect.element(dialog.getByText("Rye bread (de)")).toBeVisible();
    await expect.element(dialog.getByText("e2", { exact: true })).toBeVisible();
    await expect.element(dialog.getByText("And 23 more entries.")).toBeVisible();
    await expect
      .element(dialog.getByRole("button", { name: "Apply changes" }))
      .toHaveAttribute("aria-disabled", "true");
  });

  test("says that there are no changes", async () => {
    const { planned, schema } = planner();
    const screen = await open(editor(edit), schema);
    await review(screen);
    const dialog = reviewDialog(screen);

    await expect.element(dialog.getByText("There are no changes.")).toBeVisible();
    await expect
      .element(dialog.getByRole("button", { name: "Apply changes" }))
      .not.toBeInTheDocument();
    expect(planned).toHaveBeenCalledOnce();
    await dialog.getByRole("button", { name: "Close" }).click();
    await expect.element(screen.getByRole("button", { name: "Review changes" })).toHaveFocus();
  });

  test("shows a refused plan on the page", async () => {
    const screen = await open(editor(edit), {
      planChange: () => {
        throw reasonError(ErrorReason.CHANGE_NOT_POSSIBLE);
      },
    });
    await review(screen);

    await expect
      .element(screen.getByRole("alert"))
      .toMatchTextContent("cannot change in this way. Make a new field instead.");
  });

  test("names the field with a wrong pattern", async () => {
    const screen = await open(editor(edit), {
      planChange: () => {
        throw reasonError(ErrorReason.INVALID_PATTERN, Code.InvalidArgument, 0, "code");
      },
    });
    await review(screen);

    await expect
      .element(screen.getByRole("alert"))
      .toMatchTextContent("The pattern of the field “code” is not valid. It uses the RE2 syntax");
  });

  test("loads the new version after SCHEMA_CHANGED", async () => {
    const newer = Object.assign(clone(ContentTypeSchema, product), {
      label: "Goods",
      name: "goods",
      revision: 4n,
    });
    let type = product;
    const screen = await open(editor(edit), {
      listContentTypes: () => list(type),
      planChange: () => planResponse({ steps: [{ kind: ChangeStepKind.HIDE_TYPE }] }),
      applyChange: () => {
        type = newer;
        throw reasonError(ErrorReason.SCHEMA_CHANGED, Code.Aborted);
      },
    });
    await screen.getByLabelText("Hidden").click();
    await review(screen);
    const dialog = reviewDialog(screen);
    await dialog.getByRole("button", { name: "Apply changes" }).click();

    await expect.element(dialog.getByText("Somebody changed this content type")).toBeVisible();
    await expect.element(dialog.getByText(/Your changes on this page are lost\./)).toBeVisible();
    await dialog.getByRole("button", { name: "Load the new version" }).click();

    await expect.element(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Goods");
    await expect.poll(() => screen.router.state.location.pathname).toBe("/t/bakery/types/goods");
    await expect.element(screen.getByLabelText("Hidden")).not.toBeChecked();
    await expect.element(screen.getByRole("alertdialog")).not.toBeInTheDocument();
  });
});

test("keeps the edits when the new version cannot be loaded", async () => {
  let online = true;
  const screen = await open(editor(edit), {
    listContentTypes: () => {
      if (!online) {
        throw new ConnectError("offline", Code.Unavailable);
      }
      return list(product);
    },
    planChange: () => {
      online = false;
      throw reasonError(ErrorReason.SCHEMA_CHANGED, Code.Aborted);
    },
  });
  await screen.getByLabelText("Label", { exact: true }).fill("Goods");
  await review(screen);
  await screen.getByRole("button", { name: "Load the new version" }).click();

  await expect.element(screen.getByText("The server does not answer. Try again.")).toBeVisible();
  await expect.element(screen.getByLabelText("Label", { exact: true })).toHaveValue("Goods");
});

test("asks before it leaves the page with edits", async () => {
  const screen = await open(editor(edit), {});
  await screen.getByLabelText("Label", { exact: true }).fill("Goods");

  await screen.getByRole("link", { name: "All content types" }).click();
  const dialog = screen.getByRole("alertdialog", { name: "Leave without saving?" });
  await dialog.getByRole("button", { name: "Stay on this page" }).click();
  await expect.element(dialog).not.toBeInTheDocument();
  expect(screen.router.state.location.pathname).toBe(edit);
  await expect.element(screen.getByLabelText("Label", { exact: true })).toHaveValue("Goods");

  await screen.getByRole("link", { name: "All content types" }).click();
  await dialog.getByRole("button", { name: "Leave" }).click();
  await expect.element(screen.getByRole("table", { name: "Content types" })).toBeVisible();
});

test("leaves without a question when nothing changed", async () => {
  const screen = await open(editor(edit), {});
  await screen.getByRole("link", { name: "All content types" }).click();

  await expect.element(screen.getByRole("table", { name: "Content types" })).toBeVisible();
});

describe("type deletion", () => {
  const hidden = Object.assign(clone(ContentTypeSchema, product), { hidden: true });

  test("needs the typed name", async () => {
    const deleted = vi.fn<(...args: unknown[]) => void>();
    let types = [hidden];
    const screen = await open(admin(edit), {
      listContentTypes: () => list(...types),
      planTypeDeletion: () => ({ entryCount: 12n }),
      deleteContentType: (request) => {
        deleted(request.typeId, request.confirmName);
        types = [];
        return {};
      },
    });
    await screen.getByRole("button", { name: "Delete permanently" }).click();
    const dialog = screen.getByRole("dialog", { name: "Delete Product permanently?" });
    await expect.element(dialog.getByText("12 entries are deleted with the type.")).toBeVisible();

    const confirm = dialog.getByLabelText("Type the API name “product” to confirm");
    await confirm.fill("produkt");
    await dialog.getByRole("button", { name: "Delete permanently" }).click();
    await expect.element(confirm).toHaveAccessibleDescription("This is not the name.");
    expect(deleted).not.toHaveBeenCalled();

    await confirm.fill("product");
    await dialog.getByRole("button", { name: "Delete permanently" }).click();
    await expect.element(screen.getByText("The content type Product is deleted.")).toBeVisible();
    expect(screen.router.state.location.pathname).toBe("/t/bakery/types");
    expect(deleted).toHaveBeenCalledExactlyOnceWith(product.id, "product");
  });

  test("is blocked while other fields link to the type", async () => {
    const screen = await open(admin(edit), {
      listContentTypes: () => list(hidden),
      planTypeDeletion: () => ({
        usedBy: [{ typeName: "order", typeLabel: "Order", fieldName: "item", fieldLabel: "Item" }],
      }),
    });
    await screen.getByRole("button", { name: "Delete permanently" }).click();
    const dialog = screen.getByRole("dialog");

    await expect.element(dialog.getByText("Field “Item” of “Order”")).toBeVisible();
    await expect.element(dialog.getByRole("textbox")).not.toBeInTheDocument();
  });

  test("is not there for an editor", async () => {
    const screen = await open(editor(edit), { listContentTypes: () => list(hidden) });

    await expect.element(screen.getByRole("button", { name: "Review changes" })).toBeVisible();
    await expect
      .element(screen.getByRole("button", { name: "Delete permanently" }))
      .not.toBeInTheDocument();
  });
});

test("says that a public type is open to everybody, and shows its address", async () => {
  const screen = await open(admin(edit), {});

  await expect
    .element(screen.getByLabelText("Public without a token"))
    .toHaveAccessibleDescription(
      `Everybody can read the published entries through the content API, without a token. Address of this type in the content API: ${window.location.origin}/api/v1/bakery/content/product`,
    );
});
