import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { addMinutes } from "date-fns";
import { afterEach, describe, expect, test, vi } from "vitest";
import { userEvent } from "vitest/browser";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import {
  type CreateWebhookRequest,
  DeliveryProblem,
  DeliveryStatus,
  type UpdateWebhookRequest,
  WebhookEvent,
} from "@/gen/cmsy/v1/webhooks_pb";
import { member } from "@/test/content";
import { reasonError } from "@/test/fixtures";
import { renderApp } from "@/test/render";

type Services = NonNullable<Parameters<typeof renderApp>[0]>;

/** Sets what the browser says about the tab. */
function setTab(state: "visible" | "hidden") {
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => state });
  window.dispatchEvent(new Event("visibilitychange"));
}

afterEach(() => {
  vi.restoreAllMocks();
  Reflect.deleteProperty(document, "visibilityState");
});

const id = "0199c000-0000-7000-8000-0000000000f1";
const home = "/t/bakery/webhooks";
const at = (minutes: number) => timestampFromDate(addMinutes(new Date(), minutes));

const site = {
  id,
  settings: {
    name: "Website",
    url: "https://build.example.com/hooks/secret-path",
    events: [WebhookEvent.ENTRY_PUBLISHED],
    collectSeconds: 30,
    enabled: true,
  },
  lastStatus: DeliveryStatus.SENT,
  lastAt: at(-5),
};

const gone = {
  id: "0199c000-0000-7000-8000-0000000000f2",
  settings: {
    name: "Old server",
    url: "http://old.example.com:8080/hook",
    events: [WebhookEvent.SCHEMA_CHANGED],
    collectSeconds: 45,
    enabled: false,
  },
  lastStatus: DeliveryStatus.FAILED,
  lastAt: at(-50),
  gone: true,
};

function open(service: Services["webhooks"], path = home, role: Role = Role.ADMIN) {
  return renderApp({
    ...member(role, path),
    webhooks: { listWebhooks: () => ({ webhooks: [site, gone] }), ...service },
  });
}

type Screen = Awaited<ReturnType<typeof open>>;

async function choose(screen: Screen, name: string, action: string) {
  await screen.getByRole("button", { name: `Actions for ${name}` }).click();
  await screen.getByRole("menuitem", { name: action }).click();
}

describe("list", () => {
  test("shows the host, the state and the last result", async () => {
    const screen = await open({});
    const table = screen.getByRole("table", { name: "Webhooks" });

    await expect
      .element(table.getByRole("row", { name: /Website/ }))
      .toMatchTextContent(/build\.example\.com.*On.*Sent/);
    await expect
      .element(table.getByRole("row", { name: /Old server/ }))
      .toMatchTextContent(/old\.example\.com:8080.*Off.*410 Gone.*Failed/);
    await expect.element(table).not.toMatchTextContent("secret-path");
    await expect
      .element(table.getByRole("link", { name: "Website" }))
      .toHaveAttribute("href", `${home}/${id}`);
  });

  test("creates a webhook and shows its secret one time", async () => {
    const created = vi.fn<(request: CreateWebhookRequest) => void>();
    vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue(undefined);
    const screen = await open({
      listWebhooks: () => ({}),
      createWebhook: (request) => {
        created(request);
        if (request.settings?.url.includes("localhost")) {
          throw reasonError(ErrorReason.ADDRESS_NOT_ALLOWED, Code.InvalidArgument);
        }
        return { webhook: { settings: request.settings }, secret: "whsec_abc" };
      },
    });
    await expect.element(screen.getByText("No webhooks")).toBeVisible();
    await screen.getByRole("button", { name: "New webhook" }).click();
    const dialog = screen.getByRole("dialog", { name: "New webhook" });
    const url = dialog.getByLabelText("Address");
    const collect = dialog.getByLabelText("Waiting time to collect events");
    await expect.element(collect).toHaveValue("30");
    await expect
      .element(collect)
      .toHaveAccessibleDescription(/So one website build has many changes\./);

    await url.fill("ftp://example.com");
    for (const event of dialog.getByRole("checkbox").all()) {
      await event.click();
    }
    await dialog.getByRole("button", { name: "Create webhook" }).click();
    await expect.element(url).toHaveAccessibleDescription(/starts with https:\/\/ or http:\/\//);
    await expect
      .element(dialog.getByRole("group", { name: "Events" }))
      .toHaveAccessibleDescription("Select one or more events.");
    expect(created).not.toHaveBeenCalled();
    await url.fill("https://user:pass@example.com/hook");
    await expect.element(url).toHaveAccessibleDescription(/cannot have a user name or a password/);

    await dialog.getByLabelText("Name").fill("Website");
    await url.fill("http://localhost:3000/hook");
    await expect.element(dialog.getByText("The address has no encryption")).toBeVisible();
    await dialog.getByRole("checkbox", { name: "Entry published" }).click();
    await dialog.getByRole("button", { name: "Create webhook" }).click();
    await expect.element(url).toHaveAttribute("aria-invalid", "true");
    await expect.element(url).toHaveAccessibleDescription(/private or local network/);
    await expect.element(url).toHaveFocus();

    await url.fill("https://build.example.com/hook");
    await expect.element(url).not.toHaveAttribute("aria-invalid");
    await expect.element(dialog.getByText("The address has no encryption")).not.toBeInTheDocument();
    await collect.selectOptions("5 minutes");
    await dialog.getByRole("button", { name: "Create webhook" }).click();

    const secret = screen.getByRole("dialog", { name: "The webhook Website is created" });
    await expect.element(secret.getByLabelText("Signing secret")).toHaveValue("whsec_abc");
    await userEvent.keyboard("{Escape}");
    await expect.element(screen.getByRole("alertdialog")).toBeVisible();
    await screen.getByRole("button", { name: "Back" }).click();
    await secret.getByRole("button", { name: "Copy" }).click();
    await secret.getByRole("button", { name: "Done" }).click();
    await expect.element(secret).not.toBeInTheDocument();
    await expect.element(screen.getByRole("button", { name: "New webhook" })).toHaveFocus();
    expect(created.mock.calls.at(-1)![0].settings).toMatchObject({
      name: "Website",
      url: "https://build.example.com/hook",
      events: [WebhookEvent.ENTRY_PUBLISHED],
      collectSeconds: 300,
      enabled: true,
    });
  });

  test("changes a webhook that is gone", async () => {
    const updated = vi.fn<(request: UpdateWebhookRequest) => void>();
    const screen = await open({
      updateWebhook: (request) => {
        updated(request);
        return {};
      },
    });
    await choose(screen, "Old server", "Edit");
    const dialog = screen.getByRole("dialog", { name: "Edit Old server" });

    await expect.element(dialog.getByText("The receiver is gone")).toBeVisible();
    await expect.element(dialog.getByText("The address has no encryption")).toBeVisible();
    // A number that the list of choices does not have stays.
    await expect.element(dialog.getByLabelText("Waiting time to collect events")).toHaveValue("45");
    await dialog.getByRole("checkbox", { name: "On" }).click();
    await dialog.getByRole("button", { name: "Save" }).click();

    await expect.element(screen.getByText("The webhook Old server is saved.")).toBeVisible();
    expect(updated.mock.calls[0]![0]).toMatchObject({
      id: gone.id,
      settings: { ...gone.settings, enabled: true },
    });
  });

  test("makes a new secret and deletes", async () => {
    const calls = vi.fn<(...args: unknown[]) => void>();
    vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue(undefined);
    let webhooks = [site, gone];
    const screen = await open({
      listWebhooks: () => ({ webhooks }),
      replaceWebhookSecret: (request) => {
        calls("secret", request.id);
        return { secret: "whsec_new" };
      },
      deleteWebhook: (request) => {
        calls("delete", request.id);
        webhooks = [gone];
        return {};
      },
    });

    await choose(screen, "Website", "New secret");
    const ask = screen.getByRole("alertdialog", { name: "Make a new secret for Website?" });
    await expect.element(ask).toMatchTextContent("24 more hours");
    await ask.getByRole("button", { name: "Make new secret" }).click();
    const secret = screen.getByRole("dialog", { name: "New secret for Website" });
    await expect.element(secret.getByLabelText("Signing secret")).toHaveValue("whsec_new");
    await secret.getByRole("button", { name: "Copy" }).click();
    await userEvent.keyboard("{Escape}");
    await expect.element(secret).not.toBeInTheDocument();
    await expect.element(screen.getByRole("button", { name: "Actions for Website" })).toHaveFocus();

    await choose(screen, "Website", "Delete");
    const remove = screen.getByRole("alertdialog", { name: "Delete the webhook Website?" });
    await remove.getByRole("button", { name: "Delete" }).click();
    await expect.element(screen.getByText("The webhook Website is deleted.")).toBeVisible();
    await expect.element(screen.getByRole("button", { name: "New webhook" })).toHaveFocus();
    expect(calls.mock.calls).toEqual([
      ["secret", id],
      ["delete", id],
    ]);
  });

  test("sends a test and shows the deliveries", async () => {
    const sent = vi.fn<(id: string) => void>();
    const screen = await open({
      sendTestWebhook: (request) => {
        sent(request.id);
        return {};
      },
      listDeliveries: () => ({}),
    });
    await choose(screen, "Website", "Send test");

    await expect
      .element(screen.getByRole("heading", { name: "Deliveries of Website" }))
      .toBeVisible();
    await expect.element(screen.getByText("The test is on its way.")).toBeVisible();
    await expect.element(screen.getByText("No deliveries")).toBeVisible();
    expect(sent).toHaveBeenCalledExactlyOnceWith(id);
  });

  test("is only for administrators", async () => {
    const screen = await open({}, home, Role.EDITOR);

    await expect
      .element(screen.getByRole("heading", { name: "Administrators only" }))
      .toBeVisible();
    await expect.element(screen.getByRole("link", { name: "Webhooks" })).not.toBeInTheDocument();
  });
});

const delivery = (n: number, extra: object) => ({
  id: `0199c000-0000-7000-8000-00000000010${n}`,
  status: DeliveryStatus.SENT,
  events: [WebhookEvent.ENTRY_PUBLISHED],
  eventCount: 1,
  body: '{"type":"content.changed"}',
  attempts: 1,
  createdAt: at(-n),
  lastAttemptAt: at(-n),
  responseStatus: 200,
  durationMs: 84,
  ...extra,
});

const items = (screen: Screen) =>
  screen.getByRole("list", { name: "Deliveries" }).getByRole("listitem");

describe("deliveries", () => {
  test("shows the status, the events, the problem and the body", async () => {
    const screen = await open(
      {
        listDeliveries: () => ({
          deliveries: [
            delivery(1, {
              eventCount: 3,
              events: [WebhookEvent.ENTRY_PUBLISHED, WebhookEvent.ENTRY_DELETED],
            }),
            delivery(2, {
              status: DeliveryStatus.FAILED,
              problem: DeliveryProblem.STATUS,
              responseStatus: 301,
              attempts: 9,
            }),
            delivery(3, {
              status: DeliveryStatus.FAILED,
              events: [],
              eventCount: 0,
              problem: DeliveryProblem.TLS,
              responseStatus: 0,
            }),
            delivery(4, {
              status: DeliveryStatus.FAILED,
              problem: DeliveryProblem.SECRET,
              responseStatus: 0,
            }),
          ],
        }),
      },
      `${home}/${id}`,
    );

    await expect
      .element(items(screen).nth(0))
      .toMatchTextContent(/Sent.*3 events: Entry published, Entry deleted.*Status 200, 84 ms/);
    await expect
      .element(items(screen).nth(1))
      .toMatchTextContent(/Failed.*Attempts:9.*status 301\..*follows no redirects/);
    await expect
      .element(items(screen).nth(2))
      .toMatchTextContent(/Test.*secure connection failed.*Check the certificate/);
    await expect
      .element(items(screen).nth(3))
      .toMatchTextContent(/secret of this webhook cannot be read.*Make a new secret/);
    await expect.element(items(screen).nth(0).getByRole("region")).not.toBeInTheDocument();
    await items(screen).nth(0).getByText("Request body").click();
    await expect
      .element(
        items(screen)
          .nth(0)
          .getByRole("region", { name: /Request body of/ }),
      )
      .toHaveTextContent('{ "type": "content.changed" }');
    await expect
      .element(screen.getByText("Newest delivery: Sent."))
      .toHaveAttribute("aria-live", "polite");
  });

  test(
    "loads again while a delivery waits, but not in a hidden tab",
    { timeout: 30_000 },
    async () => {
      const listed = vi.fn<() => void>();
      let status: DeliveryStatus = DeliveryStatus.WAITING;
      const screen = await open(
        {
          listDeliveries: () => {
            listed();
            return { deliveries: [delivery(1, { status, attempts: 0, nextAttemptAt: at(0) })] };
          },
        },
        `${home}/${id}`,
      );
      await expect.element(items(screen).nth(0)).toMatchTextContent(/Waiting.*Next attempt/);
      await expect
        .element(screen.getByRole("button", { name: /Send again/ }))
        .not.toBeInTheDocument();

      setTab("hidden");
      const calls = listed.mock.calls.length;
      await new Promise((resolve) => setTimeout(resolve, 3500));
      expect(listed.mock.calls.length).toBe(calls);

      status = DeliveryStatus.SENT;
      setTab("visible");
      await expect.element(items(screen).nth(0)).toMatchTextContent(/Sent/);
      // Nothing waits, so the list does not load again.
      const done = listed.mock.calls.length;
      await new Promise((resolve) => setTimeout(resolve, 3500));
      expect(listed.mock.calls.length).toBe(done);
    },
  );

  test("loads again after 3 s, not sooner", { timeout: 30_000 }, async () => {
    const times: number[] = [];
    const screen = await open(
      {
        listDeliveries: () => {
          times.push(performance.now());
          const status = times.length > 1 ? DeliveryStatus.SENT : DeliveryStatus.COLLECTING;
          return { deliveries: [delivery(1, { status, events: [], eventCount: 0 })] };
        },
      },
      `${home}/${id}`,
    );
    await expect.element(items(screen).nth(0)).toMatchTextContent("Collects events");
    await expect.element(items(screen).nth(0)).not.toMatchTextContent("Test");

    await expect.poll(() => times.length, { timeout: 10_000 }).toBe(2);
    expect(times[1]! - times[0]!).toBeGreaterThan(2900);
  });

  test("sends a delivery again", async () => {
    const sent = vi.fn<(id: string) => void>();
    let refuse = false;
    const failed = delivery(1, {
      status: DeliveryStatus.FAILED,
      problem: DeliveryProblem.TIMEOUT,
    });
    const screen = await open(
      {
        listDeliveries: () => ({ deliveries: [failed] }),
        sendAgain: (request) => {
          if (refuse) {
            throw new ConnectError("on its way", Code.FailedPrecondition);
          }
          sent(request.deliveryId);
          return {};
        },
      },
      `${home}/${id}`,
    );

    await screen.getByRole("button", { name: /^Send again/ }).click();
    await expect.element(screen.getByText("cmsy sends the delivery again.")).toBeVisible();
    await expect.element(items(screen).nth(0)).toHaveFocus();
    expect(sent).toHaveBeenCalledExactlyOnceWith(failed.id);

    refuse = true;
    await screen.getByRole("button", { name: /^Send again/ }).click();
    await expect.element(screen.getByText(/cannot be sent now/)).toBeVisible();
  });

  test("does not send again while the webhook is off", async () => {
    const screen = await open(
      { listDeliveries: () => ({ deliveries: [delivery(1, {})] }) },
      `${home}/${gone.id}`,
    );
    const again = screen.getByRole("button", { name: /^Send again/ });

    await expect.element(again).toHaveAttribute("aria-disabled", "true");
    await expect.element(again).toHaveAccessibleDescription(/410 Gone.*This webhook is off\./);
    await expect.element(screen.getByRole("button", { name: "Send test" })).toBeEnabled();
  });

  test("has pages", async () => {
    const screen = await open(
      {
        listDeliveries: (request) =>
          request.pageToken
            ? { deliveries: [delivery(2, { attempts: 7 })] }
            : { deliveries: [delivery(1, {})], nextPageToken: "p2" },
      },
      `${home}/${id}`,
    );
    await screen.getByRole("button", { name: "Next page" }).click();
    await expect.element(items(screen).nth(0)).toMatchTextContent("Attempts:7");
    expect(screen.router.state.location.search).toBe("?page=p2");
    await screen.getByRole("button", { name: "Previous page" }).click();
    await expect.element(items(screen).nth(0)).toMatchTextContent("Attempts:1");
  });

  test("says when the webhook does not exist", async () => {
    const screen = await open({}, `${home}/0199c000-0000-7000-8000-0000000000ff`);

    await expect.element(screen.getByRole("heading", { name: "Unknown webhook" })).toBeVisible();
    await screen.getByRole("link", { name: "All webhooks" }).click();
    await expect.element(screen.getByRole("table", { name: "Webhooks" })).toBeVisible();
  });
});

test("shows the audit events of tokens and webhooks", async () => {
  const actions = [
    "api_token.created",
    "api_token.deleted",
    "webhook.created",
    "webhook.updated",
    "webhook.deleted",
    "webhook.secret_replaced",
  ];
  const screen = await renderApp({
    ...member(Role.ADMIN, "/t/bakery/audit"),
    audit: {
      listAuditEvents: () => ({
        events: actions.map((action) => ({
          id: action,
          action,
          actorName: "Anna",
          details: { name: "Website" },
        })),
      }),
    },
  });

  for (const [index, text] of [
    "created the API token Website",
    "deleted the API token Website",
    "created the webhook Website",
    "changed the webhook Website",
    "deleted the webhook Website",
    "made a new secret for the webhook Website",
  ].entries()) {
    await expect
      .element(screen.getByRole("listitem").filter({ hasText: "Anna" }).nth(index))
      .toMatchTextContent(text);
  }
});
