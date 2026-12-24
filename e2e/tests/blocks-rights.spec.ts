// Who can manage block types, and that a block cannot reach into another tenant.
import { accepts, block, blockType, fieldId } from "../blocks.ts";
import {
  asTenant,
  createEntry,
  createTenant,
  createType,
  createUser,
  expect,
  heading,
  refused,
  rpc,
  session,
  signIn,
  test,
  visit,
} from "../fixtures.ts";
import { png, upload } from "../media.ts";

const denied = { code: "permission_denied" };

/** A rich text with one picture. */
const image = (asset: string) => ({
  type: "doc",
  content: [{ type: "image", attrs: { asset } }],
});

test("a writer cannot manage block types", async ({ page, browser, api, tenant }) => {
  const { page: editor } = await session(browser, api, tenant, "ROLE_EDITOR");
  const type = await blockType(editor.request, tenant, "hero", "Hero", [
    { name: "title", label: "Title", text: {} },
  ]);
  await signIn(page, tenant, await createUser(api, tenant));
  const change = {
    type: {
      kind: "CONTENT_TYPE_KIND_BLOCK",
      name: "mine",
      label: "Mine",
      fields: [{ name: "title", label: "Title", text: {} }],
    },
  };
  const calls: [string, object][] = [
    ["PlanChange", { change }],
    ["ApplyChange", { change, planHash: "x" }],
    ["PlanTypeDeletion", { typeId: type.id }],
    ["DeleteContentType", { typeId: type.id, confirmName: "hero" }],
  ];
  for (const [method, data] of calls) {
    const call = `SchemaService/${method}`;
    expect(await refused(page.request, tenant, call, data), call).toMatchObject(denied);
  }
  // The writer reads the types, for the form.
  const { types } = await rpc<{ types: { name: string }[] }>(
    page.request,
    "SchemaService/ListContentTypes",
    {},
    asTenant(tenant),
  );
  expect(types.map((item) => item.name)).toEqual(["hero"]);
  await visit(page, `/t/${tenant.slug}/types`);
  await expect(page.getByRole("link", { name: "New block type" })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Content types" })).toHaveCount(0);
  await visit(page, `/t/${tenant.slug}/types/new?kind=block`);
  await expect(heading(page, "New block type")).toHaveCount(0);

  // Only an admin deletes a block type permanently.
  const gone = { typeId: type.id, confirmName: "hero" };
  expect(
    await refused(editor.request, tenant, "SchemaService/DeleteContentType", gone),
  ).toMatchObject(denied);
  await editor.context().close();
});

test("IDs of another tenant are refused in blocks", async ({ page, browser, api, tenant }) => {
  const other = await createTenant(api);
  const { page: neighbor } = await session(browser, api, other, "ROLE_EDITOR");
  const theirPicture = await upload(neighbor.request, other, "theirs.png", png(20, 20));
  const theirBlock = await blockType(neighbor.request, other, "secret", "Secret", [
    { name: "title", label: "Title", text: {} },
  ]);
  const theirAuthors = await createType(neighbor.request, other, {
    name: "author",
    label: "Author",
    fields: [{ name: "name", label: "Name", text: {} }],
  });
  const theirEntry = await createEntry(neighbor.request, other, theirAuthors, { name: "Theirs" });

  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const request = page.request;
  const authors = await createType(request, tenant, {
    name: "author",
    label: "Author",
    fields: [{ name: "name", label: "Name", text: {} }],
  });
  const card = await blockType(request, tenant, "card", "Card", [
    { name: "picture", label: "Picture", media: {} },
    { name: "writer", label: "Writer", relation: { targetTypeId: authors.id } },
    { name: "body", label: "Body", richText: {} },
  ]);
  const type = await createType(request, tenant, {
    name: "page",
    label: "Page",
    fields: [{ name: "content", label: "Content", ...accepts(card) }],
  });
  const content = fieldId(type, "content");
  const values: [string, object][] = [
    ["a block type", { id: crypto.randomUUID(), type: theirBlock.id, data: {} }],
    ["a picture", block(card, { picture: theirPicture.id })],
    ["an entry", block(card, { writer: theirEntry.id })],
    ["a picture in rich text", block(card, { body: image(theirPicture.id) })],
  ];
  for (const [what, value] of values) {
    const answer = await refused(request, tenant, "EntryService/CreateEntry", {
      typeId: type.id,
      values: { shared: { [content]: [value] } },
    });
    expect(answer, what).toEqual({
      code: "invalid_argument",
      reason: "ERROR_REASON_ENTRY_INVALID",
    });
  }
  // A field cannot accept their block type, or link to their entries.
  for (const settings of [
    { blocks: { blockTypeIds: [theirBlock.id] } },
    { relation: { targetTypeId: theirAuthors.id } },
  ]) {
    const change = {
      type: {
        kind: "CONTENT_TYPE_KIND_BLOCK",
        name: "thief",
        label: "Thief",
        fields: [{ name: "steal", label: "Steal", ...settings }],
      },
    };
    const answer = await refused(request, tenant, "SchemaService/PlanChange", { change });
    expect(answer.code, JSON.stringify(settings)).toMatch(
      /invalid_argument|failed_precondition|not_found/,
    );
  }
  // Nothing was made, and the other tenant did not see a use.
  const { entries } = await rpc<{ entries?: object[] }>(
    request,
    "EntryService/ListEntries",
    { typeId: type.id },
    asTenant(tenant),
  );
  expect(entries ?? []).toEqual([]);
  const { total } = await rpc<{ total?: string }>(
    neighbor.request,
    "AssetService/ListAssetUses",
    { id: theirPicture.id },
    asTenant(other),
  );
  expect(Number(total ?? 0)).toBe(0);
  await neighbor.context().close();
});
