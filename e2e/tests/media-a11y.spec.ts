// The checks of each page and dialog of the media library: axe in both themes,
// and no horizontal scroll at 320 px.
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import {
  createEntry,
  createType,
  createUser,
  expect,
  expectDialog,
  expectNoViolations,
  expectPage,
  heading,
  settle,
  signIn,
  type Tenant,
  test,
  visit,
} from "../fixtures.ts";
import { fileInput, pdf, png, sample, tiles, upload, uploadRow } from "../media.ts";

/**
 * A file of each kind, an entry that uses one of them, and a file of another
 * user. The page is signed in as a user with the role.
 */
async function fill(
  page: Page,
  api: APIRequestContext,
  tenant: Tenant,
  role: "ROLE_WRITER" | "ROLE_EDITOR" = "ROLE_EDITOR",
) {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
  const request = page.request;
  const theirs = await upload(request, tenant, "theirs.png", png(60, 40, [10, 120, 90]));
  const video = await upload(request, tenant, "clip.webm", sample("clip.webm"));
  const sound = await upload(request, tenant, "sound.mp3", sample("sound.mp3"));
  const paper = await upload(request, tenant, "a-long-name-of-a-document-".repeat(4), pdf("Text"));
  const type = await createType(request, tenant, {
    name: "article",
    label: "Article",
    titleField: "title",
    fields: [
      { name: "title", label: "Title", translated: true, text: {} },
      { name: "photo", label: "Photo", media: { kinds: ["ASSET_KIND_IMAGE"] } },
      { name: "more", label: "More files", media: { multiple: true } },
    ],
  });
  if (role === "ROLE_WRITER") {
    await signIn(page, tenant, await createUser(api, tenant, role));
  }
  const own = await upload(request, tenant, "own.png", png(300, 200));
  const entry = await createEntry(
    request,
    tenant,
    type,
    { photo: theirs.id, more: [own.id, video.id, paper.id] },
    { en: { title: "Harvest" } },
  );
  return { theirs, video, sound, paper, own, entry };
}

type Data = Awaited<ReturnType<typeof fill>>;
type Ready = (page: Page) => Locator;

const button =
  (name: string): Ready =>
  (page) =>
    page.getByRole("button", { name, exact: true });
const file =
  (name: string): Ready =>
  (page) =>
    heading(page, name);
const tile =
  (name: RegExp): Ready =>
  (page) =>
    tiles(page).getByRole("link", { name });

const pages: Record<string, (data: Data) => [path: string, ready: Ready]> = {
  library: () => ["media", tile(/own\.png/)],
  "library without a match": () => [
    "media?q=nothing&mine=1&unused=1",
    (page) => page.getByText("No file matches"),
  ],
  "page of a picture": (data) => [`media/${data.own.id}`, file("own.png")],
  "page of a used picture": (data) => [
    `media/${data.theirs.id}`,
    (page) => page.getByRole("link", { name: "Harvest" }),
  ],
  "page of a video": (data) => [`media/${data.video.id}`, file("clip.webm")],
  "page of a sound": (data) => [`media/${data.sound.id}`, file("sound.mp3")],
  "page of a document": (data) => [`media/${data.paper.id}`, button("Replace file")],
  "page of an unknown file": () => [
    "media/00000000-0000-7000-8000-000000000000",
    file("Unknown file"),
  ],
  "entry with media fields": (data) => [
    `content/article/${data.entry.id}`,
    (page) => page.getByRole("button", { name: "Remove own.png" }),
  ],
};

for (const [name, make] of Object.entries(pages)) {
  test(`the ${name} is accessible`, async ({ page, api, tenant }) => {
    const [path, ready] = make(await fill(page, api, tenant));
    await expectPage(page, `/t/${tenant.slug}/${path}`, ready(page));
  });
}

test("the empty library is accessible", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant));
  await expectPage(page, `/t/${tenant.slug}/media`, page.getByText("Upload the first file."));
});

test("the page of a file of another user is accessible", async ({ page, api, tenant }) => {
  const { theirs } = await fill(page, api, tenant, "ROLE_WRITER");
  const notice = page.getByText("You can change only your own uploads.");
  await expectPage(page, `/t/${tenant.slug}/media/${theirs.id}`, notice);
});

type Dialog = {
  name: string;
  role?: "alertdialog";
  path: (data: Data) => string;
  open: (page: Page) => Promise<unknown>;
};

const press = (page: Page, name: string) => page.getByRole("button", { name, exact: true }).click();
const entry = (data: Data) => `content/article/${data.entry.id}`;
const own = (data: Data) => `media/${data.own.id}`;

const dialogs: Dialog[] = [
  {
    name: "Choose file: Photo",
    path: entry,
    open: async (page) => {
      await press(page, "Change file: Photo");
      await expect(tiles(page.getByRole("dialog")).first()).toBeVisible();
    },
  },
  {
    name: "Add files: More files",
    path: entry,
    open: async (page) => {
      await press(page, "Add files: More files");
      await expect(tiles(page.getByRole("dialog")).first()).toBeVisible();
    },
  },
  {
    name: "Replace own.png?",
    role: "alertdialog",
    path: own,
    open: (page) =>
      fileInput(page).setInputFiles({ name: "new.png", mimeType: "image/png", buffer: png(8, 8) }),
  },
  {
    name: "Delete sound.mp3?",
    role: "alertdialog",
    path: (data) => `media/${data.sound.id}`,
    open: (page) => press(page, "Delete"),
  },
  {
    name: "Leave without saving?",
    role: "alertdialog",
    path: own,
    open: async (page) => {
      await page.getByLabel("File name").fill("other.png");
      await page.getByRole("link", { name: "All files" }).click();
    },
  },
  {
    name: "Sign out while files upload?",
    role: "alertdialog",
    path: () => "media",
    open: async (page) => {
      // The upload never gets an answer.
      await page.route("**/upload/**", () => undefined);
      await fileInput(page).setInputFiles({
        name: "slow.png",
        mimeType: "image/png",
        buffer: png(8, 8),
      });
      await expect(uploadRow(page, "slow.png")).toBeVisible();
      await press(page, "Sign out");
    },
  },
  {
    name: "Add field",
    path: () => "types/article",
    open: async (page) => {
      await press(page, "Add field");
      await page.getByRole("dialog").getByRole("button", { name: "Media", exact: true }).click();
    },
  },
];

for (const { name, role = "dialog", path, open } of dialogs) {
  test(`the dialog "${name}" is accessible`, async ({ page, api, tenant }) => {
    const data = await fill(page, api, tenant);
    const dialog = page.getByRole(role, { name });
    await expectDialog(page, `/t/${tenant.slug}/${path(data)}`, dialog, () => open(page));
  });
}

test("the list of uploads with errors is accessible", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant));
  const jpeg = sample("photo.jpg");
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
    await page.goto("about:blank");
    await visit(page, `/t/${tenant.slug}/media`);
    await fileInput(page).setInputFiles([
      { name: "a-very-long-name-".repeat(8) + ".png", mimeType: "image/png", buffer: png(8, 8) },
      { name: "cut.jpg", mimeType: "image/jpeg", buffer: jpeg.subarray(0, jpeg.length / 2) },
    ]);
    await expect(uploadRow(page, "cut.jpg")).toContainText("This picture is damaged.");
    await expect(uploadRow(page, "a-very-long-name-")).toContainText("Uploaded.");
    await expectNoViolations(page);
  }
  await page.setViewportSize({ width: 320, height: 720 });
  await settle(page);
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow, "the page is wider than 320 px").toBeLessThanOrEqual(0);
});
