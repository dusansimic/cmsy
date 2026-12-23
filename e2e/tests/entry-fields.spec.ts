// Each kind of field in the entry form, and the checks of publishing.
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import {
  addLanguage,
  asTenant,
  createEntry,
  createType,
  createUser,
  entryId,
  expect,
  expectSaved,
  getDraft,
  heading,
  refused,
  rpc,
  saveState,
  signIn,
  tabTo,
  type Tenant,
  test,
  visit,
  reload,
} from "../fixtures.ts";

const button = (within: Page | Locator, name: string) =>
  within.getByRole("button", { name, exact: true });
const input = (within: Page | Locator, label: string) => within.getByLabel(label, { exact: true });

/** A type for the targets of relations, with three entries. */
async function authors(request: APIRequestContext, tenant: Tenant) {
  const type = await createType(request, tenant, {
    name: "author",
    label: "Author",
    titleField: "name",
    fields: [{ name: "name", label: "Name", text: {} }],
  });
  const [ann, bob, cleo] = await Promise.all(
    ["Ann", "Bob", "Cleo"].map((name) => createEntry(request, tenant, type, { name })),
  );
  return { type, ann: ann!, bob: bob!, cleo: cleo! };
}

/** Nodes of rich text, as the server keeps them. */
const text = (value: string, mark?: object) => ({
  type: "text",
  text: value,
  ...(mark && { marks: [mark] }),
});
const paragraph = (...content: object[]) => ({ type: "paragraph", content });
const headingNode = (level: number, value: string) => ({
  type: "heading",
  attrs: { level },
  content: [text(value)],
});
const list = (kind: string, value: string) => ({
  type: kind,
  content: [{ type: "listItem", content: [paragraph(text(value))] }],
});

/** The titles in the list of a relation field, in their order. */
const chosen = (group: Locator) => group.getByRole("listitem").locator("span").first();

test("keeps the value of each kind of field", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const { type: author, bob, cleo } = await authors(page.request, tenant);
  const options = [
    { value: "red", label: "Red" },
    { value: "blue", label: "Blue" },
    { value: "green", label: "Green" },
  ];
  const type = await createType(page.request, tenant, {
    name: "everything",
    label: "Everything",
    titleField: "title",
    fields: [
      { name: "title", label: "Title", text: {} },
      { name: "intro", label: "Intro", longText: {} },
      { name: "address", label: "Address", slug: { sourceField: "title" } },
      { name: "stock", label: "Stock", integer: {} },
      { name: "price", label: "Price", decimal: {} },
      { name: "live", label: "Live", boolean: {} },
      { name: "released", label: "Released", date: {} },
      { name: "checked", label: "Checked", dateTime: {} },
      { name: "color", label: "Color", select: { options } },
      { name: "colors", label: "Colors", select: { options, multiple: true } },
      { name: "author", label: "Author", relation: { targetTypeId: author.id } },
      { name: "others", label: "Others", relation: { targetTypeId: author.id, multiple: true } },
    ],
  });
  await signIn(page, tenant, await createUser(api, tenant));
  await visit(page, `/t/${tenant.slug}/content/everything/new`);

  await input(page, "Title").fill("Every kind");
  await input(page, "Intro").fill("First line\nSecond line");
  await input(page, "Stock").fill("9223372036854775807");
  await input(page, "Price").fill("1234567890.000100");
  await page
    .getByRole("group", { name: "Live" })
    .getByRole("radio", { name: "No", exact: true })
    .check();
  await input(page, "Released").fill("1969-07-20");
  await input(page, "Checked").fill("2026-12-31T23:45");
  await input(page, "Color").selectOption({ label: "Blue" });
  const colors = page.getByRole("group", { name: "Colors" });
  await colors.getByRole("checkbox", { name: "Green" }).check();
  await colors.getByRole("checkbox", { name: "Red" }).check();

  const one = page.getByRole("group", { name: "Author" });
  await button(one, "Choose entry: Author").click();
  const oneDialog = page.getByRole("dialog", { name: "Choose entry: Author" });
  await oneDialog.getByRole("button", { name: /^Bob/ }).click();
  await expect(oneDialog).toBeHidden();

  const many = page.getByRole("group", { name: "Others" });
  await button(many, "Add entry: Others").click();
  const manyDialog = page.getByRole("dialog", { name: "Choose entry: Others" });
  for (const name of ["Ann", "Bob", "Cleo"]) {
    await manyDialog.getByRole("button", { name: new RegExp(`^${name}`) }).click();
  }
  await button(manyDialog, "Done").click();
  await button(many, "Move Cleo up").click();
  await button(many, "Move Cleo up").click();
  await expect(many.getByRole("listitem")).toContainText(["Cleo", "Ann", "Bob"]);
  await button(many, "Remove Ann").click();

  await expectSaved(page);
  const id = await entryId(page);
  expect((await getDraft(page.request, tenant, type, id)).shared).toMatchObject({
    title: "Every kind",
    intro: "First line\nSecond line",
    address: "every-kind",
    stock: "9223372036854775807",
    price: "1234567890.000100",
    live: false,
    released: "1969-07-20",
    color: "blue",
    colors: ["red", "green"],
    author: bob.id,
    others: [cleo.id, bob.id],
  });

  await reload(page);
  await expect(input(page, "Title")).toHaveValue("Every kind");
  await expect(input(page, "Intro")).toHaveValue("First line\nSecond line");
  await expect(input(page, "Address")).toHaveValue("every-kind");
  await expect(input(page, "Stock")).toHaveValue("9223372036854775807");
  await expect(input(page, "Price")).toHaveValue("1234567890.000100");
  await expect(
    page.getByRole("group", { name: "Live" }).getByRole("radio", { name: "No", exact: true }),
  ).toBeChecked();
  await expect(input(page, "Released")).toHaveValue("1969-07-20");
  await expect(input(page, "Checked")).toHaveValue("2026-12-31T23:45");
  await expect(input(page, "Color")).toHaveValue("blue");
  await expect(colors.getByRole("checkbox", { name: "Red" })).toBeChecked();
  await expect(colors.getByRole("checkbox", { name: "Green" })).toBeChecked();
  await expect(colors.getByRole("checkbox", { name: "Blue" })).not.toBeChecked();
  await expect(chosen(one)).toHaveText("Bob");
  await expect(many.getByRole("listitem")).toContainText(["Cleo", "Bob"]);

  // Removed values stay removed.
  await input(page, "Title").fill("");
  await page.getByRole("group", { name: "Live" }).getByRole("radio", { name: "No value" }).check();
  await input(page, "Released").fill("");
  await input(page, "Color").selectOption("");
  await button(one, "Remove Bob").click();
  await expectSaved(page);
  await reload(page);
  await expect(input(page, "Title")).toHaveValue("");
  await expect(input(page, "Released")).toHaveValue("");
  await expect(input(page, "Color")).toHaveValue("");
  await expect(one).toContainText("No entry selected.");
  const { shared } = await getDraft(page.request, tenant, type, id);
  for (const name of ["title", "live", "released", "color", "author"]) {
    expect(shared).not.toHaveProperty(name);
  }
});

test("writes rich text with each button by the keyboard only", async ({ page, api, tenant }) => {
  // Hundreds of keys, one after the other.
  test.slow();
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const type = await createType(page.request, tenant, {
    name: "post",
    label: "Post",
    fields: [{ name: "body", label: "Body", richText: {} }],
  });
  const entry = await createEntry(page.request, tenant, type);
  await visit(page, `/t/${tenant.slug}/content/post/${entry.id}`);
  const editor = page.getByRole("textbox", { name: "Body" });
  const toolbar = page.getByRole("toolbar", { name: "Formatting of Body" });
  await tabTo(page, editor);

  const lines = [
    "two",
    "three",
    "four",
    "bold",
    "italic",
    "under",
    "strike",
    "code",
    "link",
    "bullet",
    "quote",
    "number",
    "block",
    "plain",
    "break",
    "rule",
  ];
  await page.keyboard.type(lines.join("\n"));

  /** Goes to the toolbar, then to a button with the arrow keys, and presses it. */
  async function press(name: string) {
    await page.keyboard.press("Alt+F10");
    await expect(toolbar.locator(":focus")).toHaveCount(1);
    const target = button(toolbar, name);
    // Home is the first button.
    await page.keyboard.press("Home");
    for (let steps = 0; steps < 20; steps++) {
      if (await target.evaluate((element) => element === document.activeElement)) {
        break;
      }
      await page.keyboard.press("ArrowRight");
    }
    await expect(target).toBeFocused();
    await page.keyboard.press("Enter");
  }
  async function focused() {
    await expect(editor).toBeFocused();
    // For 200 ms after the focus, the editor takes a cursor at the start of the
    // text for a mistake of the browser. A person does not press keys that fast.
    await page.waitForTimeout(250);
  }
  const back = async () => {
    await page.keyboard.press("Tab");
    await focused();
  };
  /** Selects one line. The lines before it do not change their number. */
  async function select(line: string) {
    await page.keyboard.press("Control+Home");
    for (let i = 0; i < lines.indexOf(line); i++) {
      await page.keyboard.press("ArrowDown");
    }
    await page.keyboard.press("Home");
    await page.keyboard.press("Shift+End");
    expect(await page.evaluate(() => String(getSelection()))).toBe(line);
  }
  async function format(line: string, name: string) {
    await select(line);
    await press(name);
    await back();
  }

  // From the end, so that a new line does not move the lines before it.
  await select("rule");
  await page.keyboard.press("End");
  await press("Horizontal line");
  await back();
  await select("break");
  await page.keyboard.press("End");
  await press("Line break");
  await back();
  await page.keyboard.type("after");
  // A block becomes a heading and a paragraph again.
  await format("plain", "Heading 2");
  await expect(editor.locator("h2")).toHaveText("plain");
  await format("plain", "Paragraph");
  await expect(editor.locator("h2")).toHaveCount(0);
  await format("block", "Code block");
  await format("number", "Numbered list");
  await format("quote", "Quote");
  await format("bullet", "Bulleted list");

  await select("link");
  await press("Link");
  const dialog = page.getByRole("dialog", { name: "Link" });
  await expect(input(dialog, "Address")).toBeFocused();
  await page.keyboard.type("javascript:alert(1)");
  await page.keyboard.press("Enter");
  await expect(dialog.getByText(/^Use an address with http/)).toBeVisible();
  await page.keyboard.press("Control+a");
  await page.keyboard.type("https://example.com/page");
  await page.keyboard.press("Enter");
  await expect(dialog).toBeHidden();
  await focused();

  await format("code", "Code");
  await format("strike", "Strikethrough");
  await format("under", "Underline");
  await format("italic", "Italic");
  await format("bold", "Bold");
  await format("four", "Heading 4");
  await format("three", "Heading 3");
  await format("two", "Heading 2");

  // Undo and redo, at the end of the document.
  await page.keyboard.press("Control+End");
  await page.keyboard.type("last");
  await press("Undo");
  await expect(editor).not.toContainText("last");
  await press("Redo");
  await expect(editor).toContainText("last");
  await expectSaved(page);

  const expected = {
    type: "doc",
    content: [
      headingNode(2, "two"),
      headingNode(3, "three"),
      headingNode(4, "four"),
      paragraph(text("bold", { type: "bold" })),
      paragraph(text("italic", { type: "italic" })),
      paragraph(text("under", { type: "underline" })),
      paragraph(text("strike", { type: "strike" })),
      paragraph(text("code", { type: "code" })),
      paragraph(text("link", { type: "link", attrs: { href: "https://example.com/page" } })),
      list("bulletList", "bullet"),
      { type: "blockquote", content: [paragraph(text("quote"))] },
      list("orderedList", "number"),
      { type: "codeBlock", content: [text("block")] },
      paragraph(text("plain")),
      paragraph(text("break"), { type: "hardBreak" }, text("after")),
      paragraph(text("rule")),
      { type: "horizontalRule" },
      paragraph(text("last")),
    ],
  };
  expect((await getDraft(page.request, tenant, type, entry.id)).shared.body).toEqual(expected);
  await expect(editor).toContainText("last");

  await reload(page);
  await expect(editor.locator("h2")).toHaveText("two");
  await expect(editor.locator("h3")).toHaveText("three");
  await expect(editor.locator("h4")).toHaveText("four");
  await expect(editor.locator("strong")).toHaveText("bold");
  await expect(editor.locator("em")).toHaveText("italic");
  await expect(editor.locator("u")).toHaveText("under");
  await expect(editor.locator("s")).toHaveText("strike");
  await expect(editor.locator("p code")).toHaveText("code");
  await expect(editor.locator("a")).toHaveAttribute("href", "https://example.com/page");
  await expect(editor.locator("ul li")).toHaveText("bullet");
  await expect(editor.locator("blockquote")).toHaveText("quote");
  await expect(editor.locator("ol li")).toHaveText("number");
  await expect(editor.locator("pre code")).toHaveText("block");
  await expect(editor.locator("hr")).toHaveCount(1);
  await expect(editor).toContainText("last");
});

test("removes a script and an image from a pasted text", async ({ page, api, tenant }) => {
  const problems: string[] = [];
  page.on("dialog", (dialog) => problems.push(dialog.message()));
  page.on("console", (message) => {
    if (message.text().includes("Content Security Policy")) {
      problems.push(message.text());
    }
  });
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const type = await createType(page.request, tenant, {
    name: "post",
    label: "Post",
    fields: [{ name: "body", label: "Body", richText: {} }],
  });
  const entry = await createEntry(page.request, tenant, type);
  await visit(page, `/t/${tenant.slug}/content/post/${entry.id}`);
  const editor = page.getByRole("textbox", { name: "Body" });
  await tabTo(page, editor);

  // The next copy puts this into the clipboard, as a copy of a website does.
  await page.evaluate(() => {
    document.addEventListener(
      "copy",
      (event) => {
        event.clipboardData?.setData(
          "text/html",
          '<h1 onclick="window.pwned=1">Pasted title</h1>' +
            '<p style="color:red">with <strong>bold</strong>' +
            "<script>window.pwned = 2</script>" +
            '<img src="x" onerror="window.pwned = 3">' +
            '<a href="javascript:window.pwned=4">bad link</a> ' +
            '<a href="https://example.com">good link</a></p>' +
            '<iframe src="https://example.com"></iframe>',
        );
        event.clipboardData?.setData("text/plain", "plain");
        event.preventDefault();
      },
      { once: true },
    );
  });
  await page.keyboard.press("Control+c");
  await page.keyboard.press("Control+v");

  await expect(editor.locator("strong")).toHaveText("bold");
  await expectSaved(page);
  await expect(editor.locator("img:not(.ProseMirror-separator), script, iframe")).toHaveCount(0);
  await expect(editor.locator("a")).toHaveCount(1);
  expect(await page.evaluate(() => "pwned" in window)).toBe(false);
  const stored = JSON.stringify((await getDraft(page.request, tenant, type, entry.id)).shared.body);
  expect(stored).toContain("bad link");
  expect(stored).toContain('"href":"https://example.com"');
  for (const part of [
    "script",
    "img",
    "image",
    "iframe",
    "javascript",
    "pwned",
    "color",
    "onclick",
  ]) {
    expect(stored).not.toContain(part);
  }
  expect(problems).toEqual([]);
});

test("goes from a publish problem to its field", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const type = await createType(page.request, tenant, {
    name: "product",
    label: "Product",
    titleField: "name",
    fields: [
      { name: "name", label: "Name", required: true, translated: true, text: {} },
      { name: "price", label: "Price", required: true, integer: {} },
    ],
  });
  await addLanguage(page.request, tenant, "sr", "Serbian");
  const entry = await createEntry(
    page.request,
    tenant,
    type,
    {},
    { en: { name: "Bread" }, sr: {} },
  );
  await visit(page, `/t/${tenant.slug}/content/product/${entry.id}`);
  const publish = page.getByRole("dialog", { name: "Publish" });

  await button(page, "Publish").click();
  await expect(publish.getByRole("checkbox", { name: "Serbian" })).toBeDisabled();
  await expect(publish.getByRole("button", { name: "Publish" })).toBeDisabled();
  await publish.getByRole("button", { name: "Price: Enter a value." }).click();
  await expect(publish).toBeHidden();
  await expect(page.getByLabel(/^Price/)).toBeFocused();
  await expect(page.getByLabel(/^Price/)).toHaveAttribute("aria-invalid", "true");
  await expect(page.getByLabel(/^Price/)).toHaveAccessibleDescription("Enter a value.");

  await button(page, "Publish").click();
  // The problem of the language opens its tab.
  await publish.getByRole("button", { name: "Name: Enter a value." }).click();
  await expect(publish).toBeHidden();
  await expect(page.getByRole("tab", { name: /Serbian/ })).toHaveAttribute("aria-selected", "true");
  const serbian = page.getByRole("tabpanel", { name: /Serbian/ }).getByRole("textbox");
  await expect(serbian).toBeFocused();

  await serbian.fill("Hleb");
  await page.getByLabel(/^Price/).fill("3");
  await button(page, "Publish").click();
  await publish.getByRole("button", { name: "Publish" }).click();
  await expect(page.getByText("The entry is published.")).toBeVisible();
  await expect(page.getByRole("tab", { name: /Serbian.*Published/ })).toBeVisible();
});

test("says that another entry uses a slug", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const type = await createType(page.request, tenant, {
    name: "page",
    label: "Page",
    titleField: "title",
    fields: [
      { name: "title", label: "Title", text: {} },
      { name: "address", label: "Address", slug: { sourceField: "title" } },
      { name: "note", label: "Note", text: {} },
    ],
  });
  const first = await createEntry(page.request, tenant, type, { title: "Rye", address: "rye" });
  await visit(page, `/t/${tenant.slug}/content/page/new`);

  await input(page, "Note").fill("kept");
  await input(page, "Address").fill("rye");
  const address = input(page, "Address");
  await expect(address).toHaveAccessibleDescription(/Another entry has this value\./);
  await expect(saveState(page)).toHaveText("Not saved. Correct the fields with errors.");
  await expect(
    page.getByRole("link", { name: "Open the other entry in a new tab" }),
  ).toHaveAttribute("href", `/t/${tenant.slug}/content/page/${first.id}`);
  // The other fields are saved.
  const id = await entryId(page);
  await expect
    .poll(async () => (await getDraft(page.request, tenant, type, id)).shared)
    .toEqual({ note: "kept" });

  await address.fill("rye-2");
  await expectSaved(page);
  await expect(address).not.toHaveAttribute("aria-invalid", "true");
  expect((await getDraft(page.request, tenant, type, id)).shared).toEqual({
    note: "kept",
    address: "rye-2",
  });
});

test("does not delete an entry that another one uses", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const { type: author, ann } = await authors(page.request, tenant);
  const type = await createType(page.request, tenant, {
    name: "post",
    label: "Post",
    titleField: "title",
    fields: [
      { name: "title", label: "Title", text: {} },
      { name: "author", label: "Author", relation: { targetTypeId: author.id } },
    ],
  });
  const post = await createEntry(page.request, tenant, type, { title: "Bread", author: ann.id });
  await visit(page, `/t/${tenant.slug}/content/author/${ann.id}`);

  await button(page, "Delete").click();
  const dialog = page.getByRole("dialog", { name: "Delete this entry?" });
  await button(dialog, "Delete entry").click();
  await expect(dialog.getByText("1 link goes to this entry")).toBeVisible();
  await expect(dialog.getByRole("listitem")).toHaveText("Bread: Field “Author”, in the draft");
  await expect(button(dialog, "Delete entry")).toBeDisabled();
  await expect(dialog.getByRole("link", { name: "Bread" })).toHaveAttribute(
    "href",
    `/t/${tenant.slug}/content/post/${post.id}`,
  );

  // Without the link, the entry can go.
  await visit(page, `/t/${tenant.slug}/content/post/${post.id}`);
  await button(page.getByRole("group", { name: "Author" }), "Remove Ann").click();
  await expectSaved(page);
  await visit(page, `/t/${tenant.slug}/content/author/${ann.id}`);
  await button(page, "Delete").click();
  await button(dialog, "Delete entry").click();
  await expect(page.getByText("The entry is deleted.")).toBeVisible();
  await expect(page.getByRole("link", { name: "Bob" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Ann" })).toBeHidden();
});

test("a single type has one entry", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const type = await createType(page.request, tenant, {
    name: "settings",
    label: "Settings",
    kind: "CONTENT_TYPE_KIND_SINGLE",
    titleField: "name",
    fields: [{ name: "name", label: "Site name", text: {} }],
  });
  await signIn(page, tenant, await createUser(api, tenant));
  const home = `/t/${tenant.slug}`;
  await visit(page, home);
  await page.getByRole("link", { name: "Settings" }).click();
  await expect(heading(page, "Settings")).toBeVisible();
  await expect(page).toHaveURL(`${home}/content/settings`);
  await input(page, "Site name").fill("The Bakery");
  await expectSaved(page);
  // The address of a single type does not change.
  await expect(page).toHaveURL(`${home}/content/settings`);

  await reload(page);
  await expect(input(page, "Site name")).toHaveValue("The Bakery");
  await input(page, "Site name").fill("The Mill");
  await expectSaved(page);

  const { entry } = await rpc<{ entry: { id: string } }>(
    page.request,
    "EntryService/GetEntry",
    { singleTypeId: type.id },
    asTenant(tenant),
  );
  expect((await getDraft(page.request, tenant, type, entry.id)).shared).toEqual({
    name: "The Mill",
  });
  await visit(page, `${home}/content/settings/new`);
  await expect(page).toHaveURL(`${home}/content/settings`);
  await expect(input(page, "Site name")).toHaveValue("The Mill");
  expect(
    await refused(page.request, tenant, "EntryService/CreateEntry", { typeId: type.id }),
  ).toEqual({ code: "already_exists", reason: "ERROR_REASON_ENTRY_EXISTS" });
});
