// What a user can do with a file, in the pages and with direct calls.
import type { Page } from "@playwright/test";
import {
  createEntry,
  createTenant,
  createType,
  createUser,
  expect,
  refused,
  session,
  signIn,
  test,
  visit,
} from "../fixtures.ts";
import { getAsset, listAssets, png, send, upload } from "../media.ts";

const button = (page: Page, name: string) => page.getByRole("button", { name, exact: true });
const name = (page: Page) => page.getByRole("textbox", { name: "File name" });

test("a writer changes only own files that no entry uses", async ({
  page,
  api,
  tenant,
  browser,
}) => {
  const { page: editor } = await session(browser, api, tenant, "ROLE_EDITOR");
  await signIn(page, tenant, await createUser(api, tenant));
  const type = await createType(editor.request, tenant, {
    name: "article",
    label: "Article",
    titleField: "title",
    fields: [
      { name: "title", label: "Title", text: {} },
      { name: "photo", label: "Photo", media: {} },
    ],
  });
  const theirs = await upload(editor.request, tenant, "theirs.png", png(20, 20));
  const used = await upload(page.request, tenant, "used.png", png(20, 20, [1, 2, 3]));
  const mine = await upload(page.request, tenant, "mine.png", png(20, 20, [4, 5, 6]));
  await createEntry(page.request, tenant, type, { title: "Uses it", photo: used.id });

  const cases = [
    {
      asset: theirs,
      message: "You can change only your own uploads. Ask an editor to change this file.",
      refusal: { code: "permission_denied", reason: "ERROR_REASON_NOT_OWN_ASSET" },
      error: "UPLOAD_ERROR_DENIED",
    },
    {
      asset: used,
      message: "Entries use this file. Only an editor can change it.",
      refusal: { code: "failed_precondition", reason: "ERROR_REASON_ASSET_IN_USE" },
      error: "UPLOAD_ERROR_IN_USE",
    },
  ];
  for (const { asset, message, refusal, error } of cases) {
    await visit(page, `/t/${tenant.slug}/media/${asset.id}`);
    await expect(page.getByRole("alert")).toHaveText(message);
    await expect(name(page)).toHaveAttribute("readonly");
    for (const action of ["Save", "Replace file", "Delete"]) {
      await expect(button(page, action)).toHaveCount(0);
    }
    for (const slider of await page.getByRole("slider").all()) {
      await expect(slider).toBeDisabled();
    }

    const before = await getAsset(page.request, tenant, asset.id);
    const change = { id: asset.id, revision: before.revision, fileName: "taken.png" };
    expect(await refused(page.request, tenant, "AssetService/UpdateAsset", change)).toEqual(
      refusal,
    );
    expect(
      await refused(page.request, tenant, "AssetService/DeleteAsset", { id: asset.id }),
    ).toEqual(refusal);
    expect(await send(page.request, tenant, "other.png", png(8, 8), asset.id)).toMatchObject({
      status: 403,
      error,
    });
    expect(await getAsset(page.request, tenant, asset.id)).toEqual(before);
  }

  await visit(page, `/t/${tenant.slug}/media/${mine.id}`);
  await expect(name(page)).toBeEditable();
  for (const action of ["Save", "Replace file", "Delete"]) {
    await expect(button(page, action)).toBeVisible();
  }
  await expect(page.getByRole("alert")).toHaveCount(0);
  await editor.context().close();
});

test("a session gives no access to the files of another tenant", async ({
  page,
  api,
  tenant,
  browser,
}) => {
  const other = await createTenant(api);
  const { page: neighbor } = await session(browser, api, other, "ROLE_EDITOR");
  const theirs = await upload(neighbor.request, other, "theirs.png", png(20, 20));
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));

  for (const id of [undefined, theirs.id]) {
    expect(await send(page.request, other, "in.png", png(8, 8), id)).toMatchObject({
      status: 401,
      error: "UPLOAD_ERROR_DENIED",
    });
  }
  // The ID of the other tenant means nothing in the own tenant.
  expect(await send(page.request, tenant, "in.png", png(8, 8), theirs.id)).toMatchObject({
    status: 404,
    error: "UPLOAD_ERROR_NOT_FOUND",
  });
  const calls: [string, object][] = [
    ["GetAsset", { id: theirs.id }],
    ["ListAssetUses", { id: theirs.id }],
    ["UpdateAsset", { id: theirs.id, revision: "1", fileName: "taken.png" }],
    ["DeleteAsset", { id: theirs.id }],
  ];
  for (const [method, data] of calls) {
    const call = `AssetService/${method}`;
    expect(await refused(page.request, other, call, data), call).toMatchObject({
      code: "unauthenticated",
    });
    expect(await refused(page.request, tenant, call, data), call).toMatchObject({
      code: "not_found",
    });
  }
  expect(await refused(page.request, other, "AssetService/ListAssets", {})).toMatchObject({
    code: "unauthenticated",
  });
  expect(await listAssets(page.request, tenant)).toEqual([]);
  expect(await listAssets(neighbor.request, other)).toEqual([theirs]);
  await visit(page, `/t/${tenant.slug}/media/${theirs.id}`);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Unknown file");
  await neighbor.context().close();
});

test("an upload needs a session of the tenant and the origin of the server", async ({
  page,
  api,
  tenant,
  request,
  baseURL,
}) => {
  const data = png(8, 8);
  const denied = { status: 401, error: "UPLOAD_ERROR_DENIED" };
  expect(await send(request, tenant, "no.png", data)).toMatchObject(denied);
  // The deployment admin is not a user of the tenant.
  expect(await send(api, tenant, "admin.png", data)).toMatchObject(denied);
  expect(
    await send(api, tenant, "admin.png", data, undefined, {
      "Cmsy-Actor": "deployment",
      "Cmsy-Tenant": tenant.slug,
    }),
  ).toMatchObject(denied);

  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const foreign: Record<string, string>[] = [
    { Origin: "https://evil.example" },
    { "Sec-Fetch-Site": "cross-site" },
    { "Sec-Fetch-Site": "same-site" },
  ];
  for (const headers of foreign) {
    const answer = await send(page.request, tenant, "far.png", data, undefined, headers);
    expect(answer.status, JSON.stringify(headers)).toBe(403);
  }
  expect(await listAssets(page.request, tenant)).toEqual([]);
  const own = { Origin: baseURL!, "Sec-Fetch-Site": "same-origin" };
  expect(await send(page.request, tenant, "near.png", data, undefined, own)).toMatchObject({
    status: 200,
  });
});
