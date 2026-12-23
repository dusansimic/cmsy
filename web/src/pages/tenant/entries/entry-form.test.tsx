import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { userEvent } from "vitest/browser";
import { EntryStatus, FieldErrorKind } from "@/gen/cmsy/v1/entries_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { entryError, ids, summary } from "@/test/entries";
import { memory, openApp } from "@/test/entry-app";
import { anna } from "@/test/fixtures";

beforeEach(() => {
  // The time also runs by itself, so that the checks of the page can wait.
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ["setTimeout", "clearTimeout"] });
  sessionStorage.clear();
});
afterEach(() => {
  vi.useRealTimers();
});

const pause = () => vi.advanceTimersByTimeAsync(1600);

const articlePath = `/t/bakery/content/article/${ids.entry}`;
const everythingPath = `/t/bakery/content/everything/${ids.entry}`;

function openEverything(shared: Record<string, string | boolean | string[]> = {}) {
  const server = memory({
    typeId: "0199c000-0000-7000-8000-0000000000b4",
    draft: { shared, locales: [] },
  });
  return { server, screen: openApp(everythingPath, server.services) };
}

const lastShared = (server: ReturnType<typeof memory>) =>
  server.saved.mock.calls.at(-1)?.[0].changes?.shared;

describe("controls", () => {
  test("text, long text, integer and decimal stay strings", async () => {
    const { server, screen } = openEverything();
    const page = await screen;

    await page.getByLabelText("Name", { exact: true }).fill("Bread");
    await page.getByLabelText("Intro").fill("Line one\nLine two");
    await page.getByLabelText("Count").fill("007");
    await page.getByLabelText("Price").fill("12.50");
    await expect.element(page.getByLabelText("Intro")).toHaveAccessibleDescription("A short text.");
    await expect.element(page.getByLabelText("Count")).toHaveAttribute("inputmode", "numeric");
    await pause();

    await expect
      .poll(() => server.draft().shared)
      .toEqual({
        name: "Bread",
        intro: "Line one\nLine two",
        count: "007",
        price: "12.50",
      });
    await page.getByLabelText("Price").fill("");
    await pause();
    await expect.poll(() => lastShared(server)).toEqual({ price: null });
  });

  test("yes and no has a state without a value only if not required", async () => {
    const { server, screen } = openEverything({ live: true });
    const page = await screen;
    const live = page.getByRole("group", { name: "Live" });
    const agree = page.getByRole("group", { name: /Agree/ });

    await expect.element(live.getByRole("radio", { name: "Yes" })).toBeChecked();
    await expect.element(agree.getByRole("radio", { name: "No value" })).not.toBeInTheDocument();
    await live.getByRole("radio", { name: "No value" }).click();
    await agree.getByRole("radio", { name: "No", exact: true }).click();
    await pause();

    await expect.poll(() => server.draft().shared).toEqual({ agree: false });
  });

  test("date and date and time", async () => {
    const { server, screen } = openEverything();
    const page = await screen;

    await page.getByLabelText("Day").fill("2026-12-31");
    await page.getByLabelText("Moment").fill("2026-12-31T10:30");
    await expect.element(page.getByText(/Your time zone:/)).toBeVisible();
    await pause();

    await expect
      .poll(() => server.draft().shared)
      .toEqual({
        day: "2026-12-31",
        moment: new Date("2026-12-31T10:30").toISOString().replace(".000Z", "Z"),
      });
  });

  test("select and multi-select with a filter", async () => {
    const { server, screen } = openEverything({ color: "green" });
    const page = await screen;

    await expect.element(page.getByLabelText("Color")).toHaveDisplayValue("green (removed option)");
    await page.getByLabelText("Color").selectOptions("blue");
    const topics = page.getByRole("group", { name: "Topics" });
    await topics.getByRole("searchbox", { name: "Filter the options of Topics" }).fill("Topic 1");
    await topics.getByRole("checkbox", { name: "Topic 12" }).click();
    await topics.getByRole("checkbox", { name: "Topic 1", exact: true }).click();
    await pause();

    // In the order of the options.
    await expect
      .poll(() => server.draft().shared)
      .toEqual({ color: "blue", topics: ["t1", "t12"] });
  });

  test("relation to one and to many entries, with their order", async () => {
    const { server, screen } = openEverything();
    const page = await screen;

    await page.getByRole("button", { name: "Choose entry: Author" }).click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: /Anna Writer/ })
      .click();
    await expect.element(page.getByRole("dialog")).not.toBeInTheDocument();
    await expect
      .element(page.getByRole("link", { name: "Open Anna Writer in a new tab" }))
      .toHaveAttribute("href", `/t/bakery/content/person/${ids.anna}`);

    await page.getByRole("button", { name: "Add entry: Editors" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("button", { name: /Anna Writer/ }).click();
    await dialog.getByRole("button", { name: /Boris Editor/ }).click();
    await dialog.getByRole("button", { name: "Done" }).click();
    const editors = page.getByRole("group", { name: "Editors", exact: true });
    await editors.getByRole("button", { name: "Move Boris Editor up" }).click();
    await expect.element(editors).toMatchTextContent(/Boris Editor moved to position 1 of 2\./);
    await pause();

    await expect
      .poll(() => server.draft().shared)
      .toEqual({ author: ids.anna, editors: [ids.boris, ids.anna] });
    await page.getByRole("button", { name: "Remove Anna Writer" }).first().click();
    await pause();
    await expect.poll(() => server.draft().shared.author).toBeUndefined();
  });

  test("rich text with a toolbar for the keyboard and a safe link", async () => {
    const { server, screen } = openEverything();
    const page = await screen;
    const editor = page.getByRole("textbox", { name: "Body" });

    await editor.click();
    await userEvent.keyboard("Fresh bread");
    await userEvent.keyboard("{Alt>}{F10}{/Alt}");
    const toolbar = page.getByRole("toolbar", { name: "Formatting of Body" });
    await expect.element(toolbar.getByRole("button", { name: "Bold" })).toHaveFocus();
    await userEvent.keyboard("{ArrowRight}");
    await expect.element(toolbar.getByRole("button", { name: "Italic" })).toHaveFocus();
    await toolbar.getByRole("button", { name: "Heading 2" }).click();
    await expect
      .element(toolbar.getByRole("button", { name: "Heading 2" }))
      .toHaveAttribute("aria-pressed", "true");

    await toolbar.getByRole("button", { name: "Link" }).click();
    const dialog = page.getByRole("dialog", { name: "Link" });
    await dialog.getByLabelText("Address").fill("javascript:alert(1)");
    await dialog.getByRole("button", { name: "Save link" }).click();
    await expect.element(dialog.getByRole("alert")).toMatchTextContent(/http, https/);
    await dialog.getByLabelText("Address").fill("/about");
    await dialog.getByRole("button", { name: "Save link" }).click();
    await pause();

    await expect
      .poll(() => server.draft().shared.body)
      .toEqual({
        type: "doc",
        content: [
          {
            type: "heading",
            attrs: { level: 2 },
            content: [
              { type: "text", text: "Fresh bread" },
              {
                type: "text",
                text: "/about",
                marks: [{ type: "link", attrs: { href: "/about" } }],
              },
            ],
          },
        ],
      });
  });

  test("rich text goes on at the new place after a command of the keyboard", async () => {
    const { server, screen } = openEverything();
    const page = await screen;
    const editor = page.getByRole("textbox", { name: "Body" });
    const toolbar = page.getByRole("toolbar", { name: "Formatting of Body" });

    await editor.click();
    await userEvent.keyboard("one");
    await userEvent.keyboard("{Alt>}{F10}{/Alt}");
    await expect.element(toolbar.getByRole("button", { name: "Bold" })).toHaveFocus();
    const button = toolbar.getByRole("button", { name: "Line break" }).element();
    for (let steps = 0; steps < 20 && document.activeElement !== button; steps++) {
      await userEvent.keyboard("{ArrowRight}");
    }
    await userEvent.keyboard("{Enter}");
    // Back in the text, the browser still has the old cursor.
    await userEvent.tab();
    await expect.element(editor).toHaveFocus();
    await pause();
    await userEvent.keyboard("two");

    await expect
      .poll(() => server.draft().shared.body)
      .toEqual({
        type: "doc",
        content: [
          {
            type: "paragraph",
            content: [
              { type: "text", text: "one" },
              { type: "hardBreak" },
              { type: "text", text: "two" },
            ],
          },
        ],
      });
  });

  test("pasted content loses what rich text does not have", async () => {
    const { server, screen } = openEverything();
    const page = await screen;
    const editor = page.getByRole("textbox", { name: "Body" });

    await editor.click();
    const data = new DataTransfer();
    data.setData(
      "text/html",
      '<h1 style="color:red">Big</h1><p><span style="font-size:40px">size</span> <img src="x" onerror="alert(1)"><a href="javascript:alert(1)">bad</a></p><table><tbody><tr><td>cell</td></tr></tbody></table><script>alert(1)</script>',
    );
    editor
      .element()
      .dispatchEvent(
        new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }),
      );
    await pause();

    await expect.poll(() => server.saved.mock.calls.length).toBe(1);
    const body = JSON.stringify(server.draft().shared.body);
    expect(body).toContain("Big");
    expect(body).not.toMatch(/img|javascript|table|script|color|font|"heading"|"link"/);
  });
});

describe("automatic save", () => {
  test("saves after a pause and at blur, and shows the state", async () => {
    const server = memory({});
    const page = await openApp(articlePath, server.services);
    const views = page.getByLabelText("Views");

    await views.fill("8");
    await expect
      .element(page.getByTestId("save-state"))
      .toMatchTextContent("Changes not saved yet");
    expect(server.saved).not.toHaveBeenCalled();
    await pause();
    await expect.element(page.getByTestId("save-state")).toMatchTextContent(/^Saved \d/);

    await views.fill("9");
    await userEvent.tab();
    await expect.poll(() => server.saved.mock.calls.length, { timeout: 500 }).toBe(2);
    expect(server.saved.mock.calls[1]![0].revision).toBe(2n);
  });

  test("creates a new entry and changes the address without losing the focus", async () => {
    const server = memory();
    const page = await openApp("/t/bakery/content/article/new", server.services);
    const title = page.getByRole("textbox", { name: /^Title/ });

    await expect.element(page.getByText(/A new entry is saved/)).toBeVisible();
    await title.click();
    await userEvent.keyboard("Rye");
    await pause();

    await expect.poll(() => page.router.state.location.pathname).toBe(articlePath);
    await expect.element(title).toHaveFocus();
    await userEvent.keyboard(" bread");
    await expect.element(title).toHaveValue("Rye bread");
    await expect.element(page.getByRole("textbox", { name: "Slug" })).toHaveValue("rye-bread");
    await pause();
    await expect.poll(() => server.draft().locales.en?.title).toBe("Rye bread");
    expect(server.created).toHaveBeenCalledTimes(1);
  });

  test("shows the error of a field and saves the others", async () => {
    const server = memory({});
    const save = server.services.saveEntry;
    const page = await openApp(articlePath, {
      ...server.services,
      saveEntry: (request) => {
        if ("views" in (request.changes?.shared ?? {})) {
          throw entryError(ErrorReason.ENTRY_INVALID, [
            { fieldId: "views", kind: FieldErrorKind.INVALID },
          ]);
        }
        return save(request);
      },
    });

    await page.getByLabelText("Code").fill("x");
    await page.getByLabelText("Views").fill("many");
    await pause();

    await expect
      .element(page.getByLabelText("Views"))
      .toHaveAccessibleDescription("Enter a whole number.");
    await expect.element(page.getByLabelText("Views")).toHaveAttribute("aria-invalid", "true");
    await expect.poll(() => server.draft().shared.code).toBe("x");
    await expect.element(page.getByTestId("save-state")).toMatchTextContent(/fields with errors/);
    await page.getByRole("button", { name: "Show the first error" }).click();
    await expect.element(page.getByLabelText("Views")).toHaveFocus();
  });

  test("says why a save failed, and can try again", async () => {
    const server = memory({});
    let allowed = false;
    const save = server.services.saveEntry;
    const page = await openApp(articlePath, {
      ...server.services,
      saveEntry: (request) => {
        if (!allowed) {
          throw new ConnectError("no", Code.PermissionDenied);
        }
        return save(request);
      },
    });

    await page.getByLabelText("Views").fill("8");
    await pause();
    await expect
      .element(page.getByTestId("save-state"))
      .toMatchTextContent("Not saved: You are not allowed to do this.");
    await expect.element(page.getByLabelText("Views")).toHaveValue("8");

    allowed = true;
    await page.getByRole("button", { name: "Try again" }).click();
    await expect.poll(() => server.draft().shared.views).toBe("8");
  });

  test("asks before the user leaves with edits that cannot be saved", async () => {
    const server = memory({});
    const page = await openApp(articlePath, {
      ...server.services,
      saveEntry: () => {
        throw new ConnectError("no", Code.PermissionDenied);
      },
    });

    await page.getByLabelText("Views").fill("8");
    await page.getByRole("link", { name: "All entries: Article" }).click();
    const dialog = page.getByRole("alertdialog", { name: "Leave without saving?" });
    await dialog.getByRole("button", { name: "Stay on this page" }).click();
    await expect.element(page.getByLabelText("Views")).toHaveValue("8");

    await page.getByRole("link", { name: "All entries: Article" }).click();
    await dialog.getByRole("button", { name: "Leave" }).click();
    await expect.poll(() => page.router.state.location.pathname).toBe("/t/bakery/content/article");
    expect(sessionStorage.length).toBe(0);
  });

  test("saves and leaves without a question", async () => {
    const server = memory({});
    const page = await openApp(articlePath, server.services);

    await page.getByLabelText("Views").fill("8");
    await page.getByRole("link", { name: "All entries: Article" }).click();

    await expect.poll(() => page.router.state.location.pathname).toBe("/t/bakery/content/article");
    expect(server.draft().shared.views).toBe("8");
  });

  test("keeps the edits if the session ends, and brings them back", async () => {
    const server = memory({});
    const page = await openApp(articlePath, {
      ...server.services,
      saveEntry: () => {
        throw new ConnectError("sign in first", Code.Unauthenticated);
      },
    });

    await page.getByLabelText("Views").fill("8");
    await pause();
    await expect.poll(() => page.router.state.location.pathname).toBe("/t/bakery/login");
    await expect.element(page.getByText(/They stay in this tab/)).toBeVisible();

    const again = await openApp(articlePath, server.services);
    await expect.element(again.getByLabelText("Views").last()).toHaveValue("8");
    await pause();
    await expect.poll(() => server.draft().shared.views).toBe("8");
  });
});

describe("sign out", () => {
  const signOut = "Sign out";

  test("asks before edits that cannot be saved are lost", async () => {
    const server = memory({});
    const page = await openApp(articlePath, {
      ...server.services,
      saveEntry: () => {
        throw new ConnectError("no", Code.PermissionDenied);
      },
    });

    await page.getByLabelText("Views").fill("8");
    await page.getByRole("button", { name: signOut }).click();
    const dialog = page.getByRole("alertdialog", { name: "Sign out without saving?" });
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect.element(page.getByLabelText("Views")).toHaveValue("8");

    await page.getByRole("button", { name: signOut }).click();
    await dialog.getByRole("button", { name: "Sign out" }).click();
    await expect.poll(() => page.router.state.location.pathname).toBe("/t/bakery/login");
    expect(sessionStorage.length).toBe(0);
  });

  test("removes the kept edits of this user only", async () => {
    const mine = `cmsy.unsaved:bakery:${anna.id}:type:entry`;
    const other = "cmsy.unsaved:bakery:somebody:type:entry";
    const server = memory({});
    const page = await openApp(articlePath, server.services);
    await expect.element(page.getByLabelText("Views")).toBeVisible();
    sessionStorage.setItem(mine, "{}");
    sessionStorage.setItem(other, "{}");

    await page.getByRole("button", { name: signOut }).click();
    await page.getByRole("alertdialog").getByRole("button", { name: "Sign out" }).click();

    await expect.poll(() => page.router.state.location.pathname).toBe("/t/bakery/login");
    expect(Object.keys(sessionStorage)).toEqual([other]);
  });

  test("saves first and does not ask", async () => {
    const server = memory({});
    const page = await openApp(articlePath, server.services);

    await page.getByLabelText("Views").fill("8");
    await page.getByRole("button", { name: signOut }).click();

    await expect.poll(() => page.router.state.location.pathname).toBe("/t/bakery/login");
    expect(server.draft().shared.views).toBe("8");
    expect(sessionStorage.length).toBe(0);
  });
});

describe("two users", () => {
  test("merges the changes of another user and says so", async () => {
    const server = memory({});
    const page = await openApp(articlePath, server.services);
    await expect.element(page.getByLabelText("Views")).toHaveValue("7");

    server.set({
      revision: 2n,
      draft: {
        shared: { views: "7", code: "from-boris" },
        locales: [{ locale: "en", values: { title: "Rye bread", slug: "rye-bread" } }],
      },
    });
    await page.getByLabelText("Views").fill("8");
    await pause();

    await expect.element(page.getByLabelText("Code")).toHaveValue("from-boris");
    await expect.element(page.getByText(/Their changes are now in the form/)).toBeVisible();
    await expect.element(page.getByRole("dialog")).not.toBeInTheDocument();
    await expect.poll(() => server.draft().shared).toEqual({ views: "8", code: "from-boris" });
  });

  test("shows both versions of a value that both changed", async () => {
    const server = memory({});
    const save = server.services.saveEntry;
    // The first save waits, so that the user can type meanwhile.
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const page = await openApp(articlePath, {
      ...server.services,
      saveEntry: async (request) => {
        await gate;
        return save(request);
      },
    });
    await expect.element(page.getByLabelText("Views")).toHaveValue("7");

    server.set({
      revision: 2n,
      draft: {
        shared: { views: "100" },
        locales: [{ locale: "en", values: { title: "Boris bread", slug: "rye-bread" } }],
      },
    });
    await page.getByLabelText("Views").fill("8");
    await page.getByRole("textbox", { name: /^Title/ }).fill("Anna bread");
    await pause();
    release();

    const dialog = page.getByRole("dialog", { name: "Somebody else saved this entry" });
    const views = dialog.getByRole("group", { name: "Views" });
    const title = dialog.getByRole("group", { name: "Title (English)" });
    await expect.element(views).toMatchTextContent(/Your version8.*Saved version100/);
    await dialog.getByRole("button", { name: "Save selection" }).click();
    await expect.element(dialog.getByRole("alert")).toBeVisible();
    await views.getByRole("radio", { name: /Saved version/ }).click();
    await title.getByRole("radio", { name: /Your version/ }).click();
    await dialog.getByRole("button", { name: "Save selection" }).click();

    await expect.element(dialog).not.toBeInTheDocument();
    await expect.element(page.getByLabelText("Views")).toHaveValue("100");
    await expect.poll(() => server.draft().locales.en?.title).toBe("Anna bread");
    expect(server.draft().shared.views).toBe("100");
  });

  test("asks again only for a new conflict after Decide later", async () => {
    const server = memory({});
    const page = await openApp(articlePath, server.services);
    const views = page.getByLabelText("Views");
    await expect.element(views).toHaveValue("7");
    server.set({
      revision: 2n,
      draft: {
        shared: { views: "100" },
        locales: [{ locale: "en", values: { title: "Rye bread", slug: "rye-bread" } }],
      },
    });
    await views.fill("8");
    await pause();

    const dialog = page.getByRole("dialog", { name: "Somebody else saved this entry" });
    await dialog.getByRole("button", { name: "Decide later" }).click();
    await page.getByLabelText("Code").fill("mine");
    await views.fill("9");
    await pause();
    await expect.element(dialog).not.toBeInTheDocument();
    // Nothing is saved while the question is open.
    expect(server.draft().shared).toEqual({ views: "100" });

    await page.getByRole("button", { name: "Compare versions" }).click();
    await expect.element(dialog).toMatchTextContent(/Your version9.*Saved version100/);
  });
});

describe("languages", () => {
  test("shows that a draft has no translation, and can add one", async () => {
    // A deleted language can leave a draft without any.
    const server = memory({ draft: { shared: { views: "1" }, locales: [] } });
    const page = await openApp(articlePath, server.services);

    await expect.element(page.getByText("This entry has no translation")).toBeVisible();
    await page.getByRole("button", { name: "Add empty translation" }).click();
    await expect.element(page.getByText("This entry has no translation")).not.toBeInTheDocument();
    await pause();
    await expect.poll(() => Object.keys(server.draft().locales)).toEqual(["en"]);
    expect(server.saved.mock.calls[0]![0].changes?.locales).toMatchObject([{ locale: "en" }]);
  });

  test("adds, copies and removes a translation", async () => {
    const server = memory({});
    const page = await openApp(articlePath, server.services);

    await expect
      .element(page.getByRole("tab", { name: /English \(default\).*Draft/ }))
      .toHaveAttribute("aria-selected", "true");
    await expect.element(page.getByText("Same in all languages")).toBeVisible();
    await page.getByRole("tab", { name: /Serbian.*Not translated/ }).click();
    await page.getByRole("button", { name: "Copy from English" }).click();
    await expect.element(page.getByRole("textbox", { name: /^Title/ })).toHaveValue("Rye bread");
    await pause();
    await expect.poll(() => server.draft().locales.sr?.title).toBe("Rye bread");

    await page.getByRole("button", { name: "Remove Serbian translation" }).click();
    await page.getByRole("alertdialog").getByRole("button", { name: "Remove translation" }).click();
    await pause();
    await expect.poll(() => server.draft().locales.sr).toBeUndefined();
    await expect.element(page.getByRole("button", { name: "Add empty translation" })).toBeVisible();
  });

  test("does not remove a published translation", async () => {
    const server = memory({
      status: EntryStatus.PUBLISHED,
      firstPublishedAt: { seconds: 1n },
      published: {
        shared: { views: "7" },
        locales: [{ locale: "en", values: { title: "Rye bread", slug: "rye-bread" } }],
      },
    });
    const page = await openApp(articlePath, server.services);

    await expect.element(page.getByRole("tab", { name: /English.*Published/ })).toBeVisible();
    await expect
      .element(page.getByRole("button", { name: "Remove English translation" }))
      .toHaveAccessibleDescription(/Unpublish it/);
    await page.getByRole("textbox", { name: /^Title/ }).fill("Wheat bread");
    await expect.element(page.getByRole("tab", { name: /English.*Changed/ })).toBeVisible();
    // The website has the address already.
    await expect.element(page.getByRole("textbox", { name: "Slug" })).toHaveValue("rye-bread");
  });
});

/** A published version with these languages. */
const versionOf = (...codes: string[]) => ({
  shared: {},
  locales: codes.map((locale) => ({ locale, values: { title: "Rye bread" } })),
});

describe("publishing", () => {
  test("shows the problems and goes to the field", async () => {
    const server = memory({
      draft: {
        shared: {},
        locales: [
          { locale: "en", values: { title: "Rye bread" } },
          { locale: "sr", values: {} },
        ],
      },
    });
    const published = vi.fn<(locales: string[]) => void>();
    const page = await openApp(articlePath, {
      ...server.services,
      checkEntry: () => ({
        revision: 1n,
        errors: [{ fieldId: "title", locale: "sr", kind: FieldErrorKind.REQUIRED }],
        unpublishedTargets: [summary(ids.anna, "Anna Writer")],
      }),
      publishEntry: (request) => {
        published(request.locales);
        return { entry: server.set({ status: EntryStatus.PUBLISHED }) };
      },
    });

    await page.getByRole("button", { name: "Publish" }).click();
    let dialog = page.getByRole("dialog", { name: "Publish" });
    await expect.element(dialog.getByRole("checkbox", { name: "Serbian" })).toBeDisabled();
    await expect.element(dialog.getByRole("checkbox", { name: "English" })).toBeChecked();
    await expect.element(dialog.getByText(/go live|for all languages/)).toBeVisible();
    await expect.element(dialog.getByRole("link", { name: "Anna Writer" })).toBeVisible();
    await dialog.getByRole("button", { name: "Title: Enter a value." }).click();
    await expect.element(dialog).not.toBeInTheDocument();
    const title = page.getByRole("textbox", { name: /^Title/ });
    await expect.element(title).toHaveFocus();
    await expect.element(title).toHaveAccessibleDescription("Enter a value.");
    await expect
      .element(page.getByRole("tab", { name: /Serbian/ }))
      .toHaveAttribute("aria-selected", "true");

    await page.getByRole("button", { name: "Publish" }).click();
    dialog = page.getByRole("dialog", { name: "Publish" });
    await dialog.getByRole("button", { name: "Publish" }).click();
    await expect.element(page.getByText(/The entry is published\./)).toBeVisible();
    expect(published).toHaveBeenCalledExactlyOnceWith(["en"]);
  });

  test("does not publish what the editor did not see", async () => {
    const server = memory({});
    const page = await openApp(articlePath, {
      ...server.services,
      checkEntry: () => ({ revision: server.current().revision }),
      publishEntry: () => {
        throw entryError(ErrorReason.ENTRY_CHANGED);
      },
    });
    await expect.element(page.getByLabelText("Views")).toHaveValue("7");
    server.set({ revision: 2n, draft: { shared: { views: "100" }, locales: [] } });

    await page.getByRole("button", { name: "Publish" }).click();

    await expect.element(page.getByText(/publish again/)).toBeVisible();
    await expect.element(page.getByRole("dialog")).not.toBeInTheDocument();
    await expect.element(page.getByLabelText("Views")).toHaveValue("100");
  });

  test("shows the changes of another user before the dialog of publish and send back", async () => {
    const server = memory({ ready: true });
    const page = await openApp(articlePath, {
      ...server.services,
      checkEntry: () => ({ revision: server.current().revision }),
    });
    const views = page.getByLabelText("Views");
    await expect.element(views).toHaveValue("7");
    const change = (code: string) =>
      server.set({
        revision: server.current().revision + 1n,
        draft: {
          shared: { views: server.draft().shared.views!, code },
          locales: [{ locale: "en", values: { title: "Rye bread", slug: "rye-bread" } }],
        },
      });

    for (const [button, code] of [
      ["Publish", "one"],
      ["Send back", "two"],
    ] as const) {
      change(code);
      await views.fill(button === "Publish" ? "8" : "9");
      await page.getByRole("button", { name: button }).click();

      await expect.element(page.getByText(/then do the action again/)).toBeVisible();
      await expect.element(page.getByLabelText("Code")).toHaveValue(code);
      await expect.element(page.getByRole("dialog")).not.toBeInTheDocument();

      await page.getByRole("button", { name: button }).click();
      await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();
    }
  });

  test("keeps the languages that another user published when the dialog was made", async () => {
    const server = memory({
      status: EntryStatus.PUBLISHED,
      firstPublishedAt: { seconds: 1n },
      published: versionOf("en"),
    });
    const unpublished = vi.fn<(locales: string[]) => void>();
    const page = await openApp(articlePath, {
      ...server.services,
      unpublishEntry: (request) => {
        unpublished(request.locales);
        // Publishing does not change the revision.
        return { entry: server.set({ published: versionOf("sr") }) };
      },
    });

    await page.getByRole("button", { name: "Unpublish" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Unpublish" }).click();

    await expect.element(page.getByText(/Other languages of this entry stay/)).toBeVisible();
    expect(unpublished).toHaveBeenCalledExactlyOnceWith(["en"]);
    await expect
      .element(page.getByRole("tab", { name: /Serbian/ }))
      .toMatchTextContent(/Changed|Published/);
  });

  test("deletes an entry that another user published only after the user saw that", async () => {
    const server = memory({});
    const deleted = vi.fn<(published: boolean) => void>();
    const page = await openApp(articlePath, {
      ...server.services,
      deleteEntry: (request) => {
        deleted(request.published);
        if (server.current().published && !request.published) {
          throw entryError(ErrorReason.ENTRY_CHANGED);
        }
        return {};
      },
    });
    await expect.element(page.getByLabelText("Views")).toHaveValue("7");
    server.set({
      status: EntryStatus.PUBLISHED,
      firstPublishedAt: { seconds: 1n },
      published: { shared: {}, locales: [{ locale: "en", values: { title: "Rye bread" } }] },
    });

    await page.getByRole("button", { name: "Delete", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "Delete this entry?" });
    await expect.element(dialog).not.toMatchTextContent(/removed from the website/);
    await dialog.getByRole("button", { name: "Delete entry" }).click();
    await expect.element(dialog.getByText("Somebody else saved this entry.")).toBeVisible();
    await expect.element(dialog).toMatchTextContent(/removed from the website/);
    await dialog.getByRole("button", { name: "Delete entry" }).click();

    await expect.poll(() => page.router.state.location.pathname).toBe("/t/bakery/content/article");
    expect(deleted.mock.calls).toEqual([[false], [true]]);
  });

  test("says that the entry is too large", async () => {
    const server = memory({});
    const page = await openApp(articlePath, {
      ...server.services,
      saveEntry: () => {
        throw entryError(ErrorReason.ENTRY_TOO_LARGE);
      },
    });

    await page.getByLabelText("Views").fill("8");
    await pause();

    await expect
      .element(page.getByTestId("save-state"))
      .toMatchTextContent(/Not saved: This entry is too large\./);
  });

  test("unpublishes, sends back with a note and deletes an entry in use", async () => {
    const server = memory({
      status: EntryStatus.PUBLISHED,
      ready: true,
      firstPublishedAt: { seconds: 1n },
      published: { shared: {}, locales: [{ locale: "en", values: { title: "Rye bread" } }] },
    });
    const unpublished = vi.fn<(locales: string[]) => void>();
    const page = await openApp(articlePath, {
      ...server.services,
      unpublishEntry: (request) => {
        unpublished(request.locales);
        return { entry: server.current() };
      },
      sendBack: (request) => ({
        entry: server.set({
          ready: false,
          reviewNote: request.note,
          reviewNoteByName: "Anna",
        }),
      }),
      deleteEntry: () => {
        throw entryError(ErrorReason.ENTRY_IN_USE);
      },
      listEntryUses: () => ({
        total: 1n,
        uses: [{ entry: summary(ids.anna, "Anna Writer"), fieldLabel: "Favorite", inDraft: true }],
      }),
    });

    await page.getByRole("button", { name: "Unpublish" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Unpublish" }).click();
    await expect.element(page.getByRole("dialog")).not.toBeInTheDocument();
    // The languages that the dialog showed.
    expect(unpublished).toHaveBeenCalledWith(["en"]);

    await page.getByRole("button", { name: "Send back" }).click();
    const dialog = page.getByRole("dialog", { name: "Send back" });
    await dialog.getByRole("button", { name: "Send back" }).click();
    await expect.element(dialog.getByLabelText("Note")).toHaveAttribute("aria-invalid", "true");
    await dialog.getByLabelText("Note").fill("Add a photo.");
    await dialog.getByRole("button", { name: "Send back" }).click();
    await expect.element(page.getByText(/Sent back by Anna/)).toBeVisible();
    await expect.element(page.getByText(/Add a photo\./)).toBeVisible();

    await page.getByRole("button", { name: "Delete", exact: true }).click();
    const confirm = page.getByRole("dialog", { name: "Delete this entry?" });
    await confirm.getByRole("button", { name: "Delete entry" }).click();
    await expect.element(confirm.getByText(/1 link goes to this entry/)).toBeVisible();
    await expect.element(confirm.getByRole("link", { name: "Anna Writer" })).toBeVisible();
  });

  test("deletes and goes to the list", async () => {
    const server = memory({});
    const deleted = vi.fn<(revision: bigint) => void>();
    const page = await openApp(articlePath, {
      ...server.services,
      deleteEntry: (request) => {
        deleted(request.revision);
        return {};
      },
    });

    await page.getByRole("button", { name: "Delete", exact: true }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Delete entry" }).click();

    await expect.poll(() => page.router.state.location.pathname).toBe("/t/bakery/content/article");
    expect(deleted).toHaveBeenCalledWith(1n);
  });
});

describe("roles", () => {
  test("a writer marks as ready, and cannot publish or delete published content", async () => {
    const server = memory({ firstPublishedAt: { seconds: 1n }, status: EntryStatus.CHANGED });
    const ready = vi.fn<(value: boolean) => void>();
    const page = await openApp(
      articlePath,
      {
        ...server.services,
        setReady: (request) => {
          ready(request.ready);
          return { entry: server.set({ ready: request.ready }) };
        },
      },
      Role.WRITER,
    );

    await expect.element(page.getByText(/the mark goes away/)).not.toBeInTheDocument();
    await page.getByRole("button", { name: "Mark as ready" }).click();
    await expect.element(page.getByText(/This draft is ready for review/)).toBeVisible();
    // The writer sees this before the first change.
    await expect.element(page.getByText(/the mark goes away/)).toBeVisible();
    expect(ready).toHaveBeenCalledWith(true);
    await expect.element(page.getByRole("button", { name: "Remove ready mark" })).toBeVisible();
    for (const name of ["Publish", "Send back", "Unpublish", "Delete"]) {
      await expect.element(page.getByRole("button", { name, exact: true })).not.toBeInTheDocument();
    }
  });

  test("a writer can delete an entry that was never published", async () => {
    const server = memory({});
    const page = await openApp(articlePath, server.services, Role.WRITER);

    await expect.element(page.getByRole("button", { name: "Delete", exact: true })).toBeVisible();
  });
});

test("a single type has its form at the address of the type", async () => {
  const server = memory();
  const page = await openApp("/t/bakery/content/settings", server.services);

  await expect.element(page.getByRole("heading", { level: 1 })).toMatchTextContent("Site settings");
  await page.getByLabelText("Motto").fill("Bread first");
  await pause();

  await expect.poll(() => server.draft().shared).toEqual({ motto: "Bread first" });
  expect(page.router.state.location.pathname).toBe("/t/bakery/content/settings");
  await expect.element(page.getByRole("tab")).not.toBeInTheDocument();
});

test("shows that an entry does not exist", async () => {
  const page = await openApp(articlePath, memory().services);

  await expect.element(page.getByRole("heading", { name: "Unknown entry" })).toBeVisible();
});
