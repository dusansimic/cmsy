import { Code } from "@connectrpc/connect";
import { expect, test, vi } from "vitest";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { member } from "@/test/content";
import { reasonError } from "@/test/fixtures";
import { renderApp } from "@/test/render";

type Services = NonNullable<Parameters<typeof renderApp>[0]>;

const locales = [
  { code: "en", name: "English", isDefault: true },
  { code: "de", name: "German" },
  { code: "fr", name: "French", hidden: true },
];

function open(role: Role, service: Services["locales"]) {
  return renderApp({
    ...member(role, "/t/bakery/languages"),
    locales: { listLocales: () => ({ locales }), ...service },
  });
}

type Screen = Awaited<ReturnType<typeof open>>;

async function choose(screen: Screen, language: string, action: string) {
  await screen.getByRole("button", { name: `Actions for ${language}` }).click();
  await screen.getByRole("menuitem", { name: action }).click();
}

test("lists the languages with their state", async () => {
  const screen = await open(Role.EDITOR, {});
  const table = screen.getByRole("table", { name: "Languages" });

  await expect
    .element(table.getByRole("row", { name: /English/ }))
    .toMatchTextContent(/en.*Default/);
  await expect.element(table.getByRole("row", { name: /French/ })).toMatchTextContent(/fr.*Hidden/);
});

test("adds a language with a suggested name", async () => {
  const addLocale = vi.fn<(...args: unknown[]) => void>();
  const screen = await open(Role.EDITOR, {
    addLocale: (request) => {
      if (request.code === "de") {
        throw reasonError(ErrorReason.NAME_TAKEN, Code.AlreadyExists);
      }
      addLocale(request.code, request.name);
      return {};
    },
  });
  await screen.getByRole("button", { name: "Add language" }).click();
  const dialog = screen.getByRole("dialog", { name: "Add a language" });
  const code = dialog.getByLabelText("Code");
  const name = dialog.getByLabelText("Name");

  await code.fill("german!");
  await dialog.getByRole("button", { name: "Add language" }).click();
  await expect.element(code).toHaveAccessibleDescription(/Enter a language code/);

  await code.fill("de");
  await expect.element(name).toHaveValue("German");
  await dialog.getByRole("button", { name: "Add language" }).click();
  await expect.element(code).toHaveAttribute("aria-invalid", "true");

  await code.fill("de-CH");
  await expect.element(name).toHaveValue("Swiss High German");
  await name.fill("Swiss German");
  await code.fill("sr-Latn");
  // The user changed the name, so it stays.
  await expect.element(name).toHaveValue("Swiss German");
  await dialog.getByRole("button", { name: "Add language" }).click();

  await expect.element(screen.getByText("The language Swiss German is added.")).toBeVisible();
  expect(addLocale).toHaveBeenCalledExactlyOnceWith("sr-Latn", "Swiss German");
});

test("renames, hides, shows and makes a language the default", async () => {
  const updated = vi.fn<(...args: unknown[]) => void>();
  const setDefault = vi.fn<(...args: unknown[]) => void>();
  const screen = await open(Role.EDITOR, {
    updateLocale: (request) => {
      updated(request.code, request.name, request.hidden);
      return {};
    },
    setDefaultLocale: (request) => {
      setDefault(request.code);
      return {};
    },
  });

  await choose(screen, "French", "Rename");
  const rename = screen.getByRole("dialog", { name: "Rename French" });
  await rename.getByLabelText("Name").fill("Français");
  await rename.getByRole("button", { name: "Save" }).click();
  // Only the change goes to the server, so it cannot undo another change.
  await expect.poll(() => updated.mock.lastCall).toEqual(["fr", "Français", undefined]);
  await expect.element(rename).not.toBeInTheDocument();

  // A name that did not change is not sent.
  await choose(screen, "French", "Rename");
  await rename.getByRole("button", { name: "Save" }).click();
  await expect.element(rename).not.toBeInTheDocument();
  expect(updated).toHaveBeenCalledTimes(1);

  await choose(screen, "German", "Hide");
  await screen
    .getByRole("alertdialog", { name: "Hide German?" })
    .getByRole("button", { name: "Hide" })
    .click();
  await expect.element(screen.getByText("German is hidden.")).toBeVisible();
  expect(updated).toHaveBeenLastCalledWith("de", undefined, true);

  await choose(screen, "French", "Show");
  await expect.element(screen.getByText("French is visible again.")).toBeVisible();
  expect(updated).toHaveBeenLastCalledWith("fr", undefined, false);

  await choose(screen, "German", "Make default");
  await screen.getByRole("alertdialog").getByRole("button", { name: "Make default" }).click();
  await expect.element(screen.getByText("German is the default language.")).toBeVisible();
  expect(setDefault).toHaveBeenCalledExactlyOnceWith("de");
});

test("does not hide the default language, and only an admin deletes", async () => {
  const screen = await open(Role.EDITOR, {});

  await screen.getByRole("button", { name: "Actions for English" }).click();
  await expect.element(screen.getByRole("menuitem", { name: "Rename" })).toBeVisible();
  await expect.element(screen.getByRole("menuitem", { name: "Hide" })).not.toBeInTheDocument();
  await screen.unmount();

  const editor = await open(Role.EDITOR, {});
  await editor.getByRole("button", { name: "Actions for French" }).click();
  await expect.element(editor.getByRole("menuitem", { name: "Show" })).toBeVisible();
  await expect
    .element(editor.getByRole("menuitem", { name: "Delete permanently" }))
    .not.toBeInTheDocument();
});

test("deletes a hidden language after the code is typed", async () => {
  const deleted = vi.fn<(...args: unknown[]) => void>();
  let list = locales;
  const screen = await open(Role.ADMIN, {
    listLocales: () => ({ locales: list }),
    planLocaleDeletion: () => ({ entryCount: 1n }),
    deleteLocale: (request) => {
      deleted(request.code, request.confirmCode);
      list = locales.slice(0, 2);
      return {};
    },
  });

  await choose(screen, "French", "Delete permanently");
  const dialog = screen.getByRole("dialog", { name: "Delete French permanently?" });
  await expect
    .element(dialog.getByText("1 entry has a translation in this language."))
    .toBeVisible();
  const confirm = dialog.getByLabelText("Type the code “fr” to confirm");
  await confirm.fill("de");
  await dialog.getByRole("button", { name: "Delete permanently" }).click();
  await expect
    .element(confirm)
    .toHaveAccessibleDescription("This is not the code of the language.");
  expect(deleted).not.toHaveBeenCalled();

  await confirm.fill("fr");
  await dialog.getByRole("button", { name: "Delete permanently" }).click();
  await expect.element(screen.getByText("The language French is deleted.")).toBeVisible();
  expect(deleted).toHaveBeenCalledExactlyOnceWith("fr", "fr");
  // The row and its menu button are gone, so the focus goes into the content.
  await expect.element(screen.getByRole("cell", { name: "French" })).not.toBeInTheDocument();
  await expect
    .poll(() => screen.getByRole("main").element().contains(document.activeElement))
    .toBe(true);
});

const auditEvent = (id: string, action: string, details: Record<string, string>) => ({
  id,
  action,
  details,
  actorName: "Anna",
});

test("shows the new audit events", async () => {
  const screen = await renderApp({
    ...member(Role.ADMIN, "/t/bakery/audit"),
    audit: {
      listAuditEvents: () => ({
        events: [
          auditEvent("1", "content_type.created", { type: "product" }),
          auditEvent("2", "content_type.changed", { type: "page" }),
          auditEvent("3", "content_type.deleted", { type: "news" }),
          auditEvent("4", "locale.added", { code: "de" }),
          auditEvent("5", "locale.changed", { code: "fr" }),
          auditEvent("6", "locale.deleted", { code: "it" }),
          auditEvent("7", "tenant.limits_changed", { max_content_types: "40", max_fields: "120" }),
        ],
      }),
    },
  });

  const events = screen.getByRole("main").getByRole("list");
  for (const text of [
    "created the content type product",
    "changed the content type page",
    "deleted the content type news",
    "added the language de",
    "changed the language fr",
    "deleted the language it",
    "set the limits: 40 content types, 120 fields for each type",
  ]) {
    await expect.element(events).toMatchTextContent(text);
  }
});
