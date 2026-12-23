import { describe, expect, test, vi } from "vitest";
import { userEvent } from "vitest/browser";
import { EntrySort, EntryStatus, type ListEntriesRequest } from "@/gen/cmsy/v1/entries_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { at, ids, summary } from "@/test/entries";
import { memory, openApp, types } from "@/test/entry-app";

const services = () => memory().services;
const listPath = "/t/bakery/content/article";

/** The list with two entries on each of two pages. */
const openList = async (path = listPath) => {
  const listed = vi.fn<(request: ListEntriesRequest) => void>();
  const page = await openApp(path, {
    ...services(),
    listEntries: (request) => {
      listed(request);
      return {
        entries: [
          {
            ...summary(ids.entry, request.pageToken ? "Second" : "Rye bread", ids.article),
            status: EntryStatus.CHANGED,
            ready: true,
            draftLocales: ["en", "sr"],
            publishedLocales: ["en"],
            updatedAt: at,
            updatedByName: "Anna",
          },
          summary(ids.anna, "", ids.article),
        ],
        nextPageToken: request.pageToken ? "" : "p2",
      };
    },
  });
  const last = () => listed.mock.calls.at(-1)![0];
  return { page, last };
};

describe("list", () => {
  test("shows the entries and reads the filters from the address", async () => {
    const { page, last } = await openList(`${listPath}?q=rye&status=changed&lang=sr&sort=title`);
    const table = page.getByRole("table", { name: "Article" });

    await expect
      .element(table.getByRole("row", { name: /Rye bread/ }))
      .toMatchTextContent(/Changed.*Ready for review.*en.*sr.*by Anna/);
    await expect
      .element(table.getByRole("link", { name: "Untitled 000000e2" }))
      .toHaveAttribute("href", `${listPath}/${ids.anna}?lang=sr`);
    expect(last()).toMatchObject({
      typeId: ids.article,
      search: "rye",
      status: EntryStatus.CHANGED,
      locale: "sr",
      sort: EntrySort.TITLE_ASC,
    });
    await expect.element(page.getByLabelText("Search titles")).toHaveValue("rye");
    await expect.element(page.getByRole("link", { name: "New entry" })).toBeVisible();
  });

  test("puts filters and pages in the address, so that Back works", async () => {
    const { page, last } = await openList();

    await page.getByRole("button", { name: "Next page" }).click();
    await expect.element(page.getByRole("link", { name: "Second" })).toBeVisible();
    expect(page.router.state.location.search).toBe("?page=p2");
    await page.getByRole("button", { name: "Previous page" }).click();
    await expect.element(page.getByRole("link", { name: "Rye bread" })).toBeVisible();
    expect(page.router.state.location.search).toBe("");

    await page.getByLabelText("Status").selectOptions("draft");
    await page.getByLabelText("Search titles").fill("bread");
    await expect.poll(() => page.router.state.location.search).toBe("?status=draft&q=bread");
    await expect.poll(() => last().search).toBe("bread");

    await page.router.navigate(-1);
    await expect.element(page.getByLabelText("Search titles")).toHaveValue("");
    await expect.element(page.getByLabelText("Status")).toHaveValue("");
  });
});

describe("home and navigation", () => {
  test("shows the types and what waits for an editor", async () => {
    const page = await openApp("/t/bakery", {
      ...services(),
      getReviewCounts: () => ({ ready: 2n, sentBack: 1n }),
    });
    const nav = page.getByRole("navigation", { name: "Main" });

    await expect
      .element(page.getByRole("link", { name: /Article/ }))
      .toHaveAttribute("href", listPath);
    await expect.element(page.getByRole("link", { name: /Site settings.*Single/ })).toBeVisible();
    await expect.element(page.getByRole("link", { name: /^2 drafts are ready/ })).toBeVisible();
    await expect.element(page.getByRole("link", { name: /^1 draft was sent/ })).toBeVisible();
    await expect.element(nav.getByRole("link", { name: "Review (2)" })).toBeVisible();
    await expect.element(nav.getByRole("link", { name: "Sent back (1)" })).toBeVisible();
  });

  test("keeps Content current on the pages of entries", async () => {
    const page = await openApp(listPath, services(), Role.WRITER);
    const nav = page.getByRole("navigation", { name: "Main" });

    await expect
      .element(nav.getByRole("link", { name: "Content" }))
      .toHaveAttribute("aria-current", "page");
    await expect.element(nav.getByRole("link", { name: "Review" })).not.toBeInTheDocument();
    await expect.element(nav.getByRole("link", { name: "Sent back" })).not.toBeInTheDocument();
  });

  test.each([
    [Role.EDITOR, "Create the first one"],
    [Role.WRITER, "An editor must create one first"],
  ])("says what to do without types", async (role, text) => {
    const page = await openApp("/t/bakery", services(), role, []);

    await expect.element(page.getByText(new RegExp(text))).toBeVisible();
  });
});

describe("review", () => {
  const item = {
    entry: summary(ids.entry, "Rye bread", ids.article),
    readyByName: "Boris",
    readyAt: at,
    note: "Add a photo.",
    noteByName: "Anna",
    noteAt: at,
  };

  test("lists the ready drafts and loads more", async () => {
    const page = await openApp("/t/bakery/review", {
      ...services(),
      listReady: (request) =>
        request.pageToken
          ? { items: [{ ...item, entry: summary(ids.anna, "Wheat", types[1]!.id) }] }
          : { items: [item], nextPageToken: "p2" },
    });
    const list = page.getByRole("list", { name: "Ready for review" });

    await expect
      .element(list.getByRole("link", { name: "Rye bread" }))
      .toHaveAttribute("href", `${listPath}/${ids.entry}`);
    await expect.element(list).toMatchTextContent(/Marked by Boris/);
    await page.getByRole("button", { name: "Load more" }).click();
    await expect.element(list.getByRole("link", { name: "Wheat" })).toBeVisible();
    await expect.element(page.getByRole("button", { name: "Load more" })).not.toBeInTheDocument();
  });

  test("is only for editors", async () => {
    const page = await openApp("/t/bakery/review", services(), Role.WRITER);

    await expect.element(page.getByRole("heading", { name: "Editors only" })).toBeVisible();
  });

  test("shows the drafts that were sent back with the note", async () => {
    const page = await openApp(
      "/t/bakery/sent-back",
      { ...services(), listSentBack: () => ({ items: [item] }) },
      Role.WRITER,
    );

    await expect
      .element(page.getByRole("list", { name: "Sent back" }))
      .toMatchTextContent(/Rye bread.*Sent back by Anna.*Add a photo\./);
  });
});

test("the list works with the keyboard", async () => {
  const page = await openApp(listPath, services());

  await expect.element(page.getByRole("link", { name: "Anna Writer" })).toBeVisible();
  page.getByRole("link", { name: "New entry" }).element().focus();
  await userEvent.keyboard("{Enter}");
  await expect.poll(() => page.router.state.location.pathname).toBe(`${listPath}/new`);
});
