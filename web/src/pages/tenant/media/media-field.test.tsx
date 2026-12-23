/** The media field in the entry form, and the picker. */
import { create } from "@bufbuild/protobuf";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { userEvent } from "vitest/browser";
import { FieldErrorKind } from "@/gen/cmsy/v1/entries_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { AssetKind } from "@/gen/cmsy/v1/media_pb";
import { ContentTypeKind, ContentTypeSchema } from "@/gen/cmsy/v1/schema_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { entryError, ids } from "@/test/entries";
import { memory, openApp } from "@/test/entry-app";
import {
  assetIds,
  assetOf,
  bread,
  fakeUploads,
  fileOf,
  film,
  library,
  menu,
  oven,
} from "@/test/media";
import { dropUploads } from "./upload-store";

beforeEach(() => {
  // The time also runs by itself, so that the checks of the page can wait.
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ["setTimeout", "clearTimeout"] });
  sessionStorage.clear();
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  dropUploads("bakery");
});

const pause = () => vi.advanceTimersByTimeAsync(1600);

const gallery = create(ContentTypeSchema, {
  id: "0199c000-0000-7000-8000-0000000000b5",
  name: "gallery",
  label: "Gallery",
  kind: ContentTypeKind.COLLECTION,
  fields: [
    {
      id: "cover",
      name: "cover",
      label: "Cover",
      settings: { case: "media", value: { kinds: [AssetKind.IMAGE] } },
    },
    {
      id: "files",
      name: "files",
      label: "Files",
      translated: true,
      settings: { case: "media", value: { multiple: true } },
    },
  ],
});

interface Values {
  cover?: string;
  files?: string[];
  /** Also a Serbian translation. */
  serbian?: boolean;
}

function open({ cover, files, serbian }: Values = {}, related = [bread, oven]) {
  const server = memory({
    typeId: gallery.id,
    draft: {
      shared: cover ? { cover } : {},
      locales: [
        { locale: "en", values: files ? { files } : {} },
        ...(serbian ? [{ locale: "sr", values: {} }] : []),
      ],
    },
    relatedAssets: related,
  });
  const media = library(bread, oven, menu, film);
  const got = vi.fn<(id: string) => void>();
  const getAsset = media.services.getAsset!;
  media.services.getAsset = (request, context) => {
    got(request.id);
    return getAsset(request, context);
  };
  const screen = openApp(
    `/t/bakery/content/gallery/${ids.entry}`,
    server.services,
    Role.WRITER,
    [gallery],
    media.services,
  );
  return { server, media, got, screen };
}

const cover = (server: ReturnType<typeof memory>) => server.draft().shared["cover"];
const files = (server: ReturnType<typeof memory>) => server.draft().locales["en"]?.["files"];

async function choose(chosen: File[]) {
  const input = document.querySelector<HTMLInputElement>('input[type="file"]')!;
  await userEvent.upload(input, chosen);
}

test("selects one picture from the accepted kinds, and saves by itself", async () => {
  const { server, media, screen } = open();
  const page = await screen;
  const group = page.getByRole("group", { name: "Cover" });

  await expect.element(group.getByText("No file selected.")).toBeVisible();
  await group.getByRole("button", { name: "Choose file: Cover" }).click();
  const dialog = page.getByRole("dialog", { name: "Choose file: Cover" });
  await expect.element(dialog.getByRole("button", { name: /bread\.jpg/ })).toBeVisible();
  // One accepted kind needs no filter by kind.
  await expect.element(dialog.getByLabelText("Kind")).not.toBeInTheDocument();
  expect(media.listed.mock.calls.at(-1)![0].kinds).toEqual([AssetKind.IMAGE]);

  // With the keyboard only.
  dialog
    .getByRole("button", { name: /oven\.png/ })
    .element()
    .focus();
  await userEvent.keyboard("{Enter}");

  await expect.element(dialog).not.toBeInTheDocument();
  await expect.element(group.getByRole("button", { name: "Change file: Cover" })).toHaveFocus();
  await expect.element(group.getByText("oven.png")).toBeVisible();
  await expect.element(group.getByText("oven.png selected.")).toBeInTheDocument();
  await expect.element(group.getByText("No alternative text in English.")).toBeVisible();
  await expect
    .element(group.getByRole("link", { name: "Open oven.png in a new tab" }))
    .toHaveAttribute("href", `/t/bakery/media/${assetIds.oven}`);
  await pause();
  await expect.poll(() => cover(server)).toBe(assetIds.oven);
});

test("selects more files, orders and removes them", async () => {
  const { server, screen } = open({ files: [assetIds.bread] });
  const page = await screen;
  const group = page.getByRole("group", { name: "Files" });

  await expect.element(group.getByText("bread.jpg")).toBeVisible();
  // The picture has a text in English.
  await expect.element(group.getByText(/No alternative text/)).not.toBeInTheDocument();
  await group.getByRole("button", { name: "Add files: Files" }).click();
  const dialog = page.getByRole("dialog");
  const pick = (name: RegExp) => dialog.getByRole("button", { name });

  await expect.element(pick(/bread\.jpg/)).toHaveAttribute("aria-pressed", "true");
  await pick(/menu\.pdf/).click();
  await expect.element(pick(/menu\.pdf/)).toHaveAttribute("aria-pressed", "true");
  await expect
    .element(dialog.getByText("menu.pdf selected. 2 files in the field."))
    .toBeInTheDocument();
  await pick(/film\.mp4/).click();
  await pick(/menu\.pdf/).click();
  await expect
    .element(dialog.getByText("menu.pdf removed. 2 files in the field."))
    .toBeInTheDocument();
  await pick(/oven\.png/).click();
  await dialog.getByRole("button", { name: "Done" }).click();

  await group.getByRole("button", { name: "Move oven.png up" }).click();
  await group.getByRole("button", { name: "Remove bread.jpg" }).click();
  await pause();
  await expect.poll(() => files(server)).toEqual([assetIds.oven, assetIds.film]);
});

test("uploads in the picker and selects the new file at once", async () => {
  const sent = fakeUploads();
  const { server, media, screen } = open();
  const page = await screen;

  await page.getByRole("button", { name: "Choose file: Cover" }).click();
  const dialog = page.getByRole("dialog");
  await expect.element(dialog.getByRole("button", { name: "Upload file" })).toBeVisible();
  const input = document.querySelector<HTMLInputElement>('input[type="file"]')!;
  expect(input.accept).toBe("image/*");
  expect(input.multiple).toBe(false);
  await choose([fileOf("new.jpg")]);
  const fresh = assetOf({ id: "0199c000-0000-7000-8000-0000000000c9", fileName: "new.jpg" });
  media.add(fresh);
  sent[0]!.done(fresh);

  await expect.element(dialog).not.toBeInTheDocument();
  await expect.element(page.getByRole("group", { name: "Cover" })).toMatchTextContent(/new\.jpg/);
  await pause();
  await expect.poll(() => cover(server)).toBe(fresh.id);
});

test("uploads more files in the picker of many files", async () => {
  const sent = fakeUploads();
  const { server, screen } = open({ files: [assetIds.bread] });
  const page = await screen;

  await page.getByRole("button", { name: "Add files: Files" }).click();
  const dialog = page.getByRole("dialog");
  await expect.element(dialog.getByRole("button", { name: "Upload files" })).toBeVisible();
  await choose([fileOf("a.jpg"), fileOf("b.pdf", "application/pdf")]);
  const a = assetOf({ id: "0199c000-0000-7000-8000-0000000000ca", fileName: "a.jpg" });
  const b = assetOf({ id: "0199c000-0000-7000-8000-0000000000cb", fileName: "b.pdf" });
  sent[0]!.done(a);
  sent[1]!.done(b);

  await expect.element(dialog.getByText(/selected\. 3 files in the field\./)).toBeInTheDocument();
  await dialog.getByRole("button", { name: "Done" }).click();
  await pause();
  await expect.poll(() => files(server)).toEqual([assetIds.bread, a.id, b.id]);
});

test("does not select an upload of a kind that the field refuses", async () => {
  const sent = fakeUploads();
  const { screen } = open();
  const page = await screen;

  await page.getByRole("button", { name: "Choose file: Cover" }).click();
  const dialog = page.getByRole("dialog");
  await expect.element(dialog.getByRole("button", { name: "Upload file" })).toBeVisible();
  await choose([fileOf("clip.mp4", "video/mp4")]);
  sent[0]!.done(assetOf({ fileName: "clip.mp4", kind: AssetKind.VIDEO }));

  await expect
    .element(dialog.getByRole("alert"))
    .toHaveTextContent("Uploaded, but this field does not accept these files: clip.mp4");
});

test("asks for the assets that the entry does not have", async () => {
  const gone = "0199c000-0000-7000-8000-0000000000cf";
  const { got, screen } = open({ files: [assetIds.menu, gone] }, []);
  const page = await screen;
  const group = page.getByRole("group", { name: "Files" });

  await expect.element(group.getByText("menu.pdf")).toBeVisible();
  await expect.element(group.getByText("Unknown file 000000cf")).toBeVisible();
  expect(got.mock.calls.map(([id]) => id)).toContain(gone);
});

const fresh = (id: string, fileName: string, init = {}) =>
  assetOf({ id: `0199c000-0000-7000-8000-0000000000${id}`, fileName, ...init });

/** Opens the picker of a field, chooses the files and closes it at once. */
async function uploadAndClose(
  page: Awaited<ReturnType<typeof open>["screen"]>,
  button: string,
  chosen: File[],
) {
  await page.getByRole("button", { name: button }).click();
  const dialog = page.getByRole("dialog");
  await expect.element(dialog.getByRole("button", { name: /^Upload file/ })).toBeVisible();
  await choose(chosen);
  await userEvent.keyboard("{Escape}");
  await expect.element(dialog).not.toBeInTheDocument();
}

describe("uploads of a field after the dialog closed", () => {
  test("the field shows the progress and takes the file", async () => {
    const sent = fakeUploads();
    const { server, screen } = open();
    const page = await screen;
    const group = page.getByRole("group", { name: "Cover" });

    await uploadAndClose(page, "Choose file: Cover", [fileOf("new.jpg")]);
    sent[0]!.onProgress(400);
    await expect
      .element(group.getByRole("progressbar", { name: "Upload of new.jpg" }))
      .toBeVisible();
    await expect
      .element(group.getByRole("button", { name: "Cancel the upload of new.jpg" }))
      .toBeVisible();
    const asset = fresh("c9", "new.jpg");
    sent[0]!.done(asset);

    await expect.element(group.getByRole("button", { name: "Change file: Cover" })).toBeVisible();
    await expect.element(group.getByRole("progressbar")).not.toBeInTheDocument();
    await expect.element(group.getByText("new.jpg", { exact: true })).toBeVisible();
    await expect.element(group.getByText("1 file uploaded.")).toBeInTheDocument();
    await pause();
    await expect.poll(() => cover(server)).toBe(asset.id);
  });

  test("takes more files at their language, also while another one is open", async () => {
    const sent = fakeUploads();
    const { server, screen } = open({ files: [assetIds.bread], serbian: true });
    const page = await screen;

    await uploadAndClose(page, "Add files: Files", [fileOf("a.jpg"), fileOf("b.jpg")]);
    await page.getByRole("tab", { name: /Serbian/ }).click();
    const a = fresh("ca", "a.jpg");
    const b = fresh("cb", "b.jpg");
    sent[1]!.done(b);
    sent[0]!.done(a);

    await pause();
    await expect.poll(() => files(server)).toEqual([assetIds.bread, b.id, a.id]);
    expect(server.draft().locales["sr"]).toEqual({});
  });

  test("keeps the file that the user chose in the meantime", async () => {
    const sent = fakeUploads();
    const { server, screen } = open();
    const page = await screen;

    await uploadAndClose(page, "Choose file: Cover", [fileOf("new.jpg")]);
    await page.getByRole("button", { name: "Choose file: Cover" }).click();
    await page.getByRole("dialog").getByRole("button", { name: /oven/ }).click();
    sent[0]!.done(fresh("c9", "new.jpg"));

    await expect
      .element(page.getByText(/in the library, but not in their field: new\.jpg\./))
      .toBeVisible();
    await pause();
    await expect.poll(() => cover(server)).toBe(assetIds.oven);
    await page.getByRole("button", { name: "Dismiss message" }).click();
    await expect.element(page.getByText(/not in their field/)).not.toBeInTheDocument();
  });

  test("a file of a refused kind stays in the library", async () => {
    const sent = fakeUploads();
    const { server, screen } = open();
    const page = await screen;

    await uploadAndClose(page, "Choose file: Cover", [fileOf("clip.mp4", "video/mp4")]);
    sent[0]!.done(fresh("c9", "clip.mp4", { kind: AssetKind.VIDEO }));

    await expect.element(page.getByText(/not in their field: clip\.mp4\./)).toBeVisible();
    await pause();
    expect(server.saved).not.toHaveBeenCalled();
  });

  test("a removed translation does not get the file", async () => {
    const sent = fakeUploads();
    const { server, screen } = open({ serbian: true });
    const page = await screen;

    await page.getByRole("tab", { name: /Serbian/ }).click();
    await uploadAndClose(page, "Add files: Files", [fileOf("a.jpg")]);
    await page.getByRole("button", { name: "Remove Serbian translation" }).click();
    await page.getByRole("alertdialog").getByRole("button", { name: "Remove translation" }).click();
    sent[0]!.done(fresh("ca", "a.jpg"));

    await expect.element(page.getByText(/not in their field: a\.jpg\./)).toBeVisible();
    await pause();
    await expect.poll(() => Object.keys(server.draft().locales)).toEqual(["en"]);
    expect(files(server)).toBeUndefined();
  });

  test("shows an error with try again, and cancel stops the wait", async () => {
    const sent = fakeUploads();
    const { server, screen } = open({ files: [] });
    const page = await screen;
    const group = page.getByRole("group", { name: "Files" });

    await uploadAndClose(page, "Add files: Files", [fileOf("a.jpg"), fileOf("b.jpg")]);
    sent[0]!.fail();
    await group.getByRole("button", { name: "Try again: a.jpg" }).click();
    await group.getByRole("button", { name: "Cancel the upload of b.jpg" }).click();
    expect(sent[1]!.signal.aborted).toBe(true);
    const a = fresh("ca", "a.jpg");
    sent[2]!.done(a);

    await pause();
    await expect.poll(() => files(server)).toEqual([a.id]);
    await expect.element(group.getByRole("list", { name: "Uploads" })).not.toBeInTheDocument();
  });

  test("leaving the form asks first", async () => {
    const sent = fakeUploads();
    const { server, screen } = open();
    const page = await screen;
    const leave = page.getByRole("alertdialog", { name: "Leave while files upload?" });
    const back = page.getByRole("link", { name: "All entries: Gallery" });

    await uploadAndClose(page, "Choose file: Cover", [fileOf("new.jpg")]);
    await back.click();
    await expect.element(leave).toBeVisible();
    await leave.getByRole("button", { name: "Stay on this page" }).click();
    await expect.element(page.getByRole("group", { name: "Cover" })).toBeVisible();

    await back.click();
    await leave.getByRole("button", { name: "Leave" }).click();
    // The list of entries is there, so the form is gone.
    await expect.element(page.getByText("Anna Writer")).toBeVisible();
    // The upload goes on, and the file is only in the library.
    expect(sent[0]!.signal.aborted).toBe(false);
    sent[0]!.done(fresh("c9", "new.jpg"));
    await pause();
    expect(server.saved).not.toHaveBeenCalled();
  });
});

describe("errors", () => {
  test("shows a refused kind at the field", async () => {
    const { server, screen } = open();
    server.services.saveEntry = () => {
      throw entryError(ErrorReason.ENTRY_INVALID, [
        { fieldId: "cover", kind: FieldErrorKind.ASSET_KIND },
      ]);
    };
    const page = await screen;

    await page.getByRole("button", { name: "Choose file: Cover" }).click();
    await page.getByRole("dialog").getByRole("button", { name: /bread/ }).click();
    await pause();

    await expect
      .element(page.getByText("This field does not accept this kind of file."))
      .toBeVisible();
  });

  test("keeps the picker open when the file of another user comes into the field", async () => {
    const { server, screen } = open({ cover: assetIds.bread });
    const save = server.services.saveEntry;
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    Object.assign(server.services, {
      saveEntry: async (request: Parameters<typeof save>[0]) => {
        await gate;
        return save(request);
      },
    });
    const page = await screen;
    await expect.element(page.getByRole("button", { name: "Change file: Cover" })).toBeVisible();

    // Another user saves another cover, while a save of this user runs.
    server.set({
      revision: 2n,
      draft: { shared: { cover: assetIds.oven }, locales: [{ locale: "en", values: {} }] },
    });
    await page.getByRole("button", { name: "Add files: Files" }).click();
    await page.getByRole("dialog").getByRole("button", { name: /menu/ }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Done" }).click();
    await pause();
    await page.getByRole("button", { name: "Change file: Cover" }).click();
    const dialog = page.getByRole("dialog", { name: "Choose file: Cover" });
    await dialog.getByLabelText("Search names and alternative texts").fill("o");
    release();

    await expect.element(page.getByText(/Their changes are now in the form/)).toBeInTheDocument();
    await expect.element(dialog).toBeVisible();
    await expect
      .element(dialog.getByLabelText("Search names and alternative texts"))
      .toHaveValue("o");
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect
      .element(page.getByRole("group", { name: "Cover" }))
      .toMatchTextContent(/oven\.png/);
  });

  test("shows the names of the files in a conflict", async () => {
    const { server, screen } = open({ cover: assetIds.bread });
    const page = await screen;
    await expect.element(page.getByRole("button", { name: "Change file: Cover" })).toBeVisible();

    // Another user saves the menu.
    server.set({
      revision: 2n,
      draft: { shared: { cover: assetIds.menu }, locales: [{ locale: "en", values: {} }] },
      relatedAssets: [menu],
    });
    await page.getByRole("button", { name: "Change file: Cover" }).click();
    await page.getByRole("dialog").getByRole("button", { name: /oven/ }).click();
    await pause();

    const dialog = page.getByRole("dialog", { name: "Somebody else saved this entry" });
    await expect
      .element(dialog.getByRole("radio", { name: /Your version.*oven\.png/ }))
      .toBeVisible();
    await expect
      .element(dialog.getByRole("radio", { name: /Saved version.*menu\.pdf/ }))
      .toBeVisible();
  });
});
