import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code } from "@connectrpc/connect";
import { addDays, endOfDay, format } from "date-fns";
import { afterEach, expect, test, vi } from "vitest";
import { userEvent } from "vitest/browser";
import { ApiTokenKind, type CreateApiTokenRequest } from "@/gen/cmsy/v1/api_tokens_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { member } from "@/test/content";
import { reasonError } from "@/test/fixtures";
import { renderApp } from "@/test/render";

type Services = NonNullable<Parameters<typeof renderApp>[0]>;

afterEach(() => {
  vi.restoreAllMocks();
});

const apiUrl = "https://cms.example.com/api/v1/bakery";
const at = (days: number) => timestampFromDate(addDays(new Date(), days));

const tokens = [
  {
    id: "0199c000-0000-7000-8000-0000000000e1",
    name: "Website",
    kind: ApiTokenKind.PUBLISHED,
    hint: "a1b2",
    createdAt: at(-10),
    createdByName: "Anna",
    lastUsedAt: at(-1),
    expiresAt: at(30),
  },
  {
    id: "0199c000-0000-7000-8000-0000000000e2",
    name: "Old preview",
    kind: ApiTokenKind.PREVIEW,
    hint: "c3d4",
    createdAt: at(-100),
    expiresAt: at(-2),
  },
];

function open(service: Services["apiTokens"], role: Role = Role.ADMIN) {
  return renderApp({
    ...member(role, "/t/bakery/api-tokens"),
    apiTokens: { listApiTokens: () => ({ tokens, apiUrl }), ...service },
  });
}

type Screen = Awaited<ReturnType<typeof open>>;

const overlay = () => document.querySelector('[data-slot="dialog-overlay"]')!;
const clickOutside = () => userEvent.click(overlay(), { position: { x: 5, y: 5 } });

test("shows the address of the API and the tokens", async () => {
  const screen = await open({});
  const table = screen.getByRole("table", { name: "API tokens" });

  await expect.element(screen.getByLabelText("API address")).toHaveValue(apiUrl);
  await expect
    .element(screen.getByRole("link", { name: "Schema" }))
    .toHaveAttribute("href", `${apiUrl}/schema`);
  await expect
    .element(screen.getByRole("link", { name: "OpenAPI document" }))
    .toHaveAccessibleDescription(/If no type is public, they need a token/);
  await expect
    .element(table.getByRole("row", { name: /Website/ }))
    .toMatchTextContent(/Published.*…a1b2.*by Anna.*ago/);
  const old = table.getByRole("row", { name: /Old preview/ });
  await expect.element(old).toMatchTextContent(/Preview.*…c3d4.*Never.*Expired/);
  await expect
    .element(table.getByRole("row", { name: /Website/ }))
    .not.toMatchTextContent("Expired");
});

test("creates a token and shows it one time", async () => {
  const created = vi.fn<(request: CreateApiTokenRequest) => void>();
  const write = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue(undefined);
  const screen = await open({
    listApiTokens: () => ({ apiUrl }),
    createApiToken: (request) => {
      created(request);
      return {
        apiToken: { name: request.name, kind: request.kind },
        secret: "cmsy_pre_secret",
      };
    },
  });
  await expect.element(screen.getByText("No tokens")).toBeVisible();
  const button = screen.getByRole("button", { name: "New token" });
  await button.click();
  const dialog = screen.getByRole("dialog", { name: "New API token" });
  const name = dialog.getByLabelText("Name");

  await dialog.getByRole("button", { name: "Create token" }).click();
  await expect.element(name).toHaveAccessibleDescription(/Enter a value\./);
  await name.fill(" Website ");
  await expect
    .element(dialog.getByRole("radio", { name: "Preview" }))
    .toHaveAccessibleDescription(/Never put it in a public website\./);
  await dialog.getByRole("radio", { name: "Preview" }).click();
  await dialog.getByLabelText("End").selectOptions("Own date");
  const date = dialog.getByLabelText("Last day");
  await date.fill("2020-01-01");
  await dialog.getByRole("button", { name: "Create token" }).click();
  await expect.element(date).toHaveAccessibleDescription(/Select today or a later day\./);
  expect(created).not.toHaveBeenCalled();
  const day = addDays(new Date(), 10);
  await date.fill(format(day, "yyyy-MM-dd"));
  await dialog.getByRole("button", { name: "Create token" }).click();

  const secret = screen.getByRole("dialog", { name: "The token Website is created" });
  await expect.element(secret.getByLabelText("Token")).toHaveValue("cmsy_pre_secret");
  await expect.element(secret.getByText(/This token reads drafts\./)).toBeVisible();
  await expect
    .element(secret.getByLabelText("Example with curl"))
    .toHaveValue(`curl -H "Authorization: Bearer cmsy_pre_secret" ${apiUrl}/schema`);
  expect(created.mock.calls[0]![0]).toMatchObject({ name: "Website", kind: ApiTokenKind.PREVIEW });
  expect(timestampDate(created.mock.calls[0]![0].expiresAt!)).toEqual(endOfDay(day));

  // Not copied: Escape, a click outside and "Done" ask first.
  const question = screen.getByRole("alertdialog", { name: "Close without copying?" });
  await userEvent.keyboard("{Escape}");
  await question.getByRole("button", { name: "Back" }).click();
  await expect.element(question).not.toBeInTheDocument();
  await clickOutside();
  await question.getByRole("button", { name: "Back" }).click();
  await expect.element(question).not.toBeInTheDocument();
  await secret.getByRole("button", { name: "Done" }).click();
  await expect.element(question).toBeVisible();
  await userEvent.keyboard("{Escape}");
  await expect.element(question).not.toBeInTheDocument();
  await expect.element(secret).toBeVisible();

  await secret.getByRole("button", { name: "Copy" }).first().click();
  expect(write).toHaveBeenCalledWith("cmsy_pre_secret");
  await userEvent.keyboard("{Escape}");
  await expect.element(secret).not.toBeInTheDocument();
  await expect.element(button).toHaveFocus();
});

test("closes without copying after the question, and creates without an end", async () => {
  const created = vi.fn<(request: CreateApiTokenRequest) => void>();
  const screen = await open({
    createApiToken: (request) => {
      created(request);
      return { apiToken: { name: request.name, kind: request.kind }, secret: "cmsy_pub_x" };
    },
  });
  await screen.getByRole("button", { name: "New token" }).click();
  await screen.getByLabelText("Name").fill("Shop");
  await screen.getByRole("button", { name: "Create token" }).click();

  const secret = screen.getByRole("dialog", { name: "The token Shop is created" });
  await secret.getByRole("button", { name: "Done" }).click();
  await screen.getByRole("button", { name: "Close without copying" }).click();

  await expect.element(secret).not.toBeInTheDocument();
  expect(created.mock.calls[0]![0].expiresAt).toBeUndefined();
  expect(created.mock.calls[0]![0].kind).toBe(ApiTokenKind.PUBLISHED);
  expect(document.body.innerHTML).not.toContain("cmsy_pub_x");
});

test("says when the site has too many tokens", async () => {
  const screen = await open({
    createApiToken: () => {
      throw reasonError(ErrorReason.LIMIT_REACHED, Code.ResourceExhausted);
    },
  });
  await screen.getByRole("button", { name: "New token" }).click();
  await screen.getByLabelText("Name").fill("One more");
  await screen.getByRole("button", { name: "Create token" }).click();

  await expect.element(screen.getByText(/at most 50 tokens/)).toBeVisible();
});

test("deletes a token after a question", async () => {
  const deleted = vi.fn<(id: string) => void>();
  const screen = await open({
    listApiTokens: () => ({ tokens: deleted.mock.calls.length ? [] : [tokens[0]!], apiUrl }),
    deleteApiToken: (request) => {
      deleted(request.id);
      return {};
    },
  });
  await screen.getByRole("button", { name: "Delete Website" }).click();
  const dialog = screen.getByRole("alertdialog", { name: "Delete the token Website?" });
  await dialog.getByRole("button", { name: "Delete" }).click();

  await expect.element(screen.getByText("The token Website is deleted.")).toBeVisible();
  await expect.element(screen.getByText("No tokens")).toBeVisible();
  await expect.element(screen.getByRole("button", { name: "New token" })).toHaveFocus();
  expect(deleted).toHaveBeenCalledExactlyOnceWith(tokens[0]!.id);
});

test("is only for administrators", async () => {
  const listed = vi.fn<() => void>();
  const screen: Screen = await open(
    {
      listApiTokens: () => {
        listed();
        return {};
      },
    },
    Role.EDITOR,
  );

  await expect.element(screen.getByRole("heading", { name: "Administrators only" })).toBeVisible();
  await expect.element(screen.getByRole("link", { name: "API tokens" })).not.toBeInTheDocument();
  expect(listed).not.toHaveBeenCalled();
});
