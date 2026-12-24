import { afterEach, describe, expect, test, vi } from "vitest";
import { userEvent } from "vitest/browser";
import { AssetSort, UploadError } from "@/gen/cmsy/v1/assets_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { AssetKind } from "@/gen/cmsy/v1/media_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { ids, locales, summary } from "@/test/entries";
import { memory, openApp, types } from "@/test/entry-app";
import { reasonError, signInFirst } from "@/test/fixtures";
import { member } from "@/test/content";
import { renderApp } from "@/test/render";
import { assetIds, assetOf, bread, fakeUploads, fileOf, library, menu, oven } from "@/test/media";
import { dropUploads } from "./upload-store";

afterEach(() => {
  dropUploads("bakery");
  vi.restoreAllMocks();
});

const home = "/t/bakery/media";
const breadPath = `${home}/${assetIds.bread}`;

function open(path: string, server = library(bread, oven, menu), role: Role = Role.EDITOR) {
  return {
    server,
    screen: openApp(path, memory().services, role, types, server.services),
  };
}

/** True if the browser asks before a reload. */
const asks = () => !window.dispatchEvent(new Event("beforeunload", { cancelable: true }));

/** Puts files into the hidden input, as the file window of the browser does. */
async function choose(files: File[], input = 0) {
  const element = document.querySelectorAll<HTMLInputElement>('input[type="file"]')[input]!;
  await userEvent.upload(element, files);
}

describe("library", () => {
  test("reads the filters from the address and writes them back", async () => {
    const { server, screen } = open(`${home}?q=bre&kind=image&sort=name&mine=1`);
    const page = await screen;

    await expect.element(page.getByRole("link", { name: /bread\.jpg/ })).toBeVisible();
    expect(server.listed.mock.calls.at(-1)![0]).toMatchObject({
      search: "bre",
      kinds: [AssetKind.IMAGE],
      sort: AssetSort.NAME,
      mine: true,
      unused: false,
    });
    await expect
      .element(page.getByRole("searchbox", { name: "Search names and alternative texts" }))
      .toHaveValue("bre");

    // The address changes before the page shows it. A step that does not wait for
    // the page can act on the old filters, which then come back. So each step
    // waits until the list asks with the new ones.
    const listed = (filters: object) =>
      expect.poll(() => server.listed.mock.calls.at(-1)![0]).toMatchObject(filters);
    await page.getByRole("searchbox").fill("");
    // The box writes the address after a short wait.
    await listed({ search: "" });
    expect(page.router.state.location.search).not.toContain("q=");
    await page.getByLabelText("Kind").selectOptions("Other files");
    await listed({ kinds: [AssetKind.FILE] });
    await page.getByRole("checkbox", { name: "Not used" }).click();
    await listed({ unused: true });
    await page.getByRole("checkbox", { name: "My uploads" }).click();
    await listed({ mine: false });

    await expect
      .element(page.getByRole("link", { name: /menu\.pdf.*File.*2\.4 MB/ }))
      .toBeVisible();
    await expect.element(page.getByRole("link", { name: /bread/ })).not.toBeInTheDocument();
    await expect
      .poll(() => page.router.state.location.search)
      .toBe("?kind=file&unused=1&sort=name");
  });

  test("shows more pages with Previous and Next", async () => {
    const server = library();
    server.services.listAssets = (request) => ({
      assets: [request.pageToken ? oven : assetOf({ inUse: true })],
      nextPageToken: request.pageToken ? "" : "p2",
    });
    const page = await open(home, server).screen;

    await expect.element(page.getByRole("link", { name: /bread\.jpg.*In use/ })).toBeVisible();
    await page.getByRole("button", { name: "Next page" }).click();
    await expect.element(page.getByRole("link", { name: /oven\.png/ })).toBeVisible();
    expect(page.router.state.location.search).toBe("?page=p2");
    await page.getByRole("button", { name: "Previous page" }).click();
    await expect.element(page.getByRole("link", { name: /bread\.jpg/ })).toBeVisible();
    expect(page.router.state.location.search).toBe("");
  });

  test("is in the navigation of a writer", async () => {
    const page = await open(home, library(), Role.WRITER).screen;
    const nav = page.getByRole("navigation", { name: "Main" });

    await expect
      .element(nav.getByRole("link", { name: "Media" }))
      .toHaveAttribute("aria-current", "page");
    await expect.element(page.getByText("No files", { exact: true })).toBeVisible();
  });

  test("uploads files with progress, cancel and try again", async () => {
    const sent = fakeUploads();
    const server = library();
    const page = await open(home, server).screen;

    await expect.element(page.getByRole("button", { name: "Upload files" })).toBeVisible();
    await choose([fileOf("a.jpg"), fileOf("b.jpg"), fileOf("c.jpg"), fileOf("d.jpg")]);

    await expect.element(page.getByText("Uploading 4 files.")).toBeInTheDocument();
    expect(sent).toHaveLength(2);
    sent[0]!.onProgress(500);
    await expect
      .element(page.getByRole("progressbar", { name: "Upload of a.jpg" }))
      .toHaveAttribute("value", "50");

    await page.getByRole("button", { name: "Cancel the upload of b.jpg" }).click();
    expect(sent[1]!.signal.aborted).toBe(true);
    await expect.poll(() => sent.length).toBe(3);

    server.add(assetOf({ fileName: "a.jpg" }));
    sent[0]!.done(assetOf({ fileName: "a.jpg" }));
    await expect.poll(() => sent.length).toBe(4);
    sent[2]!.refuse(422, UploadError.BROKEN_IMAGE);
    sent[3]!.refuse(413, UploadError.TOO_LARGE);

    await expect.element(page.getByText("1 file uploaded. 2 uploads failed.")).toBeInTheDocument();
    await expect.element(page.getByText("This picture is damaged.")).toBeVisible();
    await expect.element(page.getByText("The file is too large.")).toBeVisible();
    // The grid loads again.
    await expect.element(page.getByRole("link", { name: /^a\.jpg/ })).toBeVisible();

    await page.getByRole("button", { name: "Try again: c.jpg" }).click();
    expect(sent).toHaveLength(5);
    await page.getByRole("button", { name: "Remove d.jpg from the uploads" }).click();
    await page.getByRole("button", { name: "Clear uploaded" }).click();
    const uploads = page.getByRole("list", { name: "Uploads" });
    await expect.element(uploads).toMatchTextContent(/^c\.jpg/);
  });

  test("takes dropped files, goes on in other pages and asks before a reload", async () => {
    const sent = fakeUploads();
    const page = await open(home).screen;
    await expect.element(page.getByRole("link", { name: /bread/ })).toBeVisible();

    const data = new DataTransfer();
    data.items.add(fileOf("drop.jpg"));
    window.dispatchEvent(new DragEvent("drop", { dataTransfer: data, cancelable: true }));
    await expect.element(page.getByRole("list", { name: "Uploads" })).toMatchTextContent(/drop/);

    expect(asks()).toBe(true);
    await page.getByRole("link", { name: "Content", exact: true }).click();
    await expect.element(page.getByRole("heading", { name: /Welcome/ })).toBeVisible();
    expect(sent[0]!.signal.aborted).toBe(false);

    await page.getByRole("link", { name: "Media" }).click();
    await expect.element(page.getByRole("list", { name: "Uploads" })).toMatchTextContent(/drop/);
    sent[0]!.done(bread);
    await expect.element(page.getByRole("link", { name: "Details of bread.jpg" })).toBeVisible();
    expect(asks()).toBe(false);
  });

  test("goes to the sign-in page when an upload finds no session", async () => {
    const sent = fakeUploads();
    const base = member(Role.EDITOR, home);
    let ended = false;
    const page = await renderApp({
      ...base,
      assets: library(bread).services,
      entries: memory().services,
      profile: {
        getMe: () => {
          if (ended) {
            throw signInFirst();
          }
          return base.profile.getMe();
        },
      },
    });
    await expect.element(page.getByRole("button", { name: "Upload files" })).toBeVisible();
    await choose([fileOf("a.jpg")]);

    ended = true;
    sent[0]!.refuse(401, UploadError.DENIED);

    await expect.poll(() => page.router.state.location.pathname).toBe("/t/bakery/login");
    expect(page.router.state.location.search).toBe(`?next=${encodeURIComponent(home)}`);
  });

  test("asks at sign out while files upload, and then forgets them", async () => {
    const sent = fakeUploads();
    const page = await open(home).screen;
    await expect.element(page.getByRole("button", { name: "Upload files" })).toBeVisible();
    await choose([fileOf("a.jpg")]);

    await page.getByRole("button", { name: "Sign out" }).click();
    const dialog = page.getByRole("alertdialog", { name: "Sign out while files upload?" });
    await dialog.getByRole("button", { name: "Sign out" }).click();

    await expect.poll(() => page.router.state.location.pathname).toBe("/t/bakery/login");
    expect(sent[0]!.signal.aborted).toBe(true);
  });
});

describe("details", () => {
  test("saves only the changed values", async () => {
    const { server, screen } = open(breadPath);
    const page = await screen;

    await expect.element(page.getByRole("heading", { name: "bread.jpg" })).toBeVisible();
    await expect.element(page.getByText(/Everyone who has the address/)).toBeVisible();
    await expect.element(page.getByLabelText("Address")).toHaveValue(bread.url);
    await expect.element(page.getByText("No entry uses this file.")).toBeVisible();
    const save = page.getByRole("button", { name: "Save" });
    await expect.element(save).toBeDisabled();

    await page.getByLabelText("Alternative text: Serbian").fill("Hleb");
    await save.click();

    await expect.element(page.getByText("Saved.", { exact: true })).toBeVisible();
    expect(server.updated.mock.calls[0]![0]).toMatchObject({
      id: assetIds.bread,
      revision: 1n,
      altTexts: [{ locale: "sr", text: "Hleb" }],
    });
    expect(server.updated.mock.calls[0]![0].fileName).toBeUndefined();
    expect(server.updated.mock.calls[0]![0].focus).toBeUndefined();
    await expect.element(save).toBeDisabled();
  });

  test("moves the focus point with the keyboard and with a click", async () => {
    const { server, screen } = open(breadPath);
    const page = await screen;
    const across = page.getByRole("slider", { name: "Horizontal position" });
    const down = page.getByRole("slider", { name: "Vertical position" });

    await expect.element(across).toHaveAttribute("aria-valuetext", "50% from the left");
    across.element().focus();
    await userEvent.keyboard("{ArrowRight}{ArrowRight}");
    down.element().focus();
    await userEvent.keyboard("{Home}");
    await expect.element(across).toHaveValue("52");
    await page.getByRole("button", { name: "Save" }).click();
    await expect.poll(() => server.find(assetIds.bread).focus).toMatchObject({ x: 0.52, y: 0 });

    await page.getByTestId("focus-picture").click({ position: { x: 1, y: 1 } });
    await expect.element(across).toHaveValue("0");
    await expect.element(down).toHaveValue("0");
  });

  test("loads again after a change of another user and keeps the edits", async () => {
    const { server, screen } = open(breadPath);
    const page = await screen;

    await page.getByLabelText("File name").fill("rye.jpg");
    server.set(assetIds.bread, {
      revision: 5n,
      altTexts: assetOf({ altTexts: [{ locale: "sr", text: "Raz" }] }).altTexts,
    });
    await page.getByRole("button", { name: "Save" }).click();

    await expect
      .element(page.getByRole("alert"))
      .toMatchTextContent(/Somebody else changed this file.*your changes stay/);
    await expect.element(page.getByLabelText("Alternative text: Serbian")).toHaveValue("Raz");
    await expect.element(page.getByLabelText("File name")).toHaveValue("rye.jpg");
    await page.getByRole("button", { name: "Save" }).click();
    await expect.element(page.getByRole("heading", { name: "rye.jpg" })).toBeVisible();
    expect(server.updated.mock.calls[1]![0]).toMatchObject({ revision: 5n, fileName: "rye.jpg" });
  });

  test("refuses a wrong name and asks before the edits are lost", async () => {
    const { server, screen } = open(breadPath);
    const page = await screen;
    const name = page.getByLabelText("File name");

    await name.fill("a/b.jpg");
    await page.getByRole("button", { name: "Save" }).click();
    await expect.element(name).toHaveAccessibleDescription("Use a name without / and \\.");
    await expect.element(name).toHaveFocus();
    expect(server.updated).not.toHaveBeenCalled();

    await page.getByRole("link", { name: "All files" }).click();
    const dialog = page.getByRole("alertdialog", { name: "Leave without saving?" });
    await dialog.getByRole("button", { name: "Leave" }).click();
    await expect.element(page.getByRole("link", { name: /oven/ })).toBeVisible();
  });

  test("a writer can only read the file of another user", async () => {
    const server = library(assetOf({ mine: false, canChange: false }));
    const page = await open(breadPath, server, Role.WRITER).screen;

    await expect.element(page.getByText(/You can change only your own uploads/)).toBeVisible();
    await expect.element(page.getByLabelText("File name")).toHaveAttribute("readonly");
    await expect.element(page.getByRole("slider", { name: "Vertical position" })).toBeDisabled();
    await expect.element(page.getByRole("button", { name: "Save" })).not.toBeInTheDocument();
    await expect
      .element(page.getByRole("button", { name: "Replace file" }))
      .not.toBeInTheDocument();
    await expect.element(page.getByRole("button", { name: "Delete" })).not.toBeInTheDocument();
    await expect.element(page.getByRole("link", { name: "Download" })).toBeVisible();
  });

  test("an editor cannot delete a used file, and sees where it is used", async () => {
    const server = library(assetOf({ inUse: true }));
    server.services.listAssetUses = () => ({
      uses: [
        {
          entry: summary(ids.anna, "Anna Writer"),
          fieldLabel: "Portrait",
          inDraft: true,
          inPublished: true,
        },
      ],
      total: 3n,
    });
    const page = await open(breadPath, server).screen;
    const remove = page.getByRole("button", { name: "Delete" });

    await expect.element(remove).toBeDisabled();
    await expect.element(remove).toHaveAccessibleDescription(/entries use it/);
    await expect
      .element(page.getByRole("link", { name: "Anna Writer" }))
      .toHaveAttribute("href", `/t/bakery/content/person/${ids.anna}`);
    await expect
      .element(page.getByText(/Person, Field “Portrait”, in the draft, in the published/))
      .toBeVisible();
    await expect.element(page.getByText("And 2 more links.")).toBeVisible();
  });

  test("deletes a file that no entry uses", async () => {
    const { server, screen } = open(breadPath);
    const page = await screen;

    await page.getByRole("button", { name: "Delete" }).click();
    await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).click();

    await expect.element(page.getByText("The file is deleted.")).toBeVisible();
    await expect.poll(() => page.router.state.location.pathname).toBe(home);
    expect(server.deleted).toHaveBeenCalledWith(assetIds.bread);
  });

  test("tells why a deletion fails", async () => {
    const server = library(bread);
    server.services.deleteAsset = () => {
      throw reasonError(ErrorReason.ASSET_IN_USE);
    };
    const page = await open(breadPath, server).screen;

    await page.getByRole("button", { name: "Delete" }).click();
    const dialog = page.getByRole("alertdialog");
    await dialog.getByRole("button", { name: "Delete" }).click();
    await expect.element(dialog.getByRole("alert")).toHaveTextContent("Entries use this file.");
  });

  test("replaces the file after a question", async () => {
    const sent = fakeUploads();
    const { server, screen } = open(breadPath);
    const page = await screen;
    await expect.element(page.getByRole("button", { name: "Replace file" })).toBeVisible();

    await choose([fileOf("new.jpg")]);
    const dialog = page.getByRole("alertdialog", { name: "Replace bread.jpg?" });
    await expect.element(dialog).toMatchTextContent(/new\.jpg.*after its next build or load/);
    expect(sent).toHaveLength(0);
    await dialog.getByRole("button", { name: "Replace file" }).click();

    expect(sent[0]!.url).toBe(`/upload/bakery/${assetIds.bread}`);
    server.set(assetIds.bread, { version: 2, revision: 2n });
    sent[0]!.done(server.find(assetIds.bread));
    await expect.element(page.getByText("1 file uploaded.")).toBeInTheDocument();
    await expect
      .element(page.getByText("Version", { exact: true }).element().parentElement)
      .toHaveTextContent("Version2");
  });

  test("shows a player for a video and a link for other files", async () => {
    const page = await open(`${home}/${assetIds.menu}`).screen;

    await expect
      .element(page.getByRole("link", { name: "Open the file in a new tab" }))
      .toBeVisible();
    await expect.element(page.getByRole("slider")).not.toBeInTheDocument();
    await expect
      .element(page.getByLabelText(`Alternative text: ${locales[0]!.name}`))
      .not.toBeInTheDocument();
  });

  test("tells that a file does not exist", async () => {
    const page = await open(`${home}/${assetIds.film}`).screen;

    await expect.element(page.getByRole("heading", { name: "Unknown file" })).toBeVisible();
  });
});
