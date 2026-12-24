/** The deliveries of one webhook, newest first. */
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { Code, ConnectError } from "@connectrpc/connect";
import { keepPreviousData, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useEffect, useId, useRef } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router";
import { errorDetail } from "@/api/errors";
import { useErrorText } from "@/api/use-error-text";
import { Pager } from "@/components/list-controls";
import { PageHeading } from "@/components/page-heading";
import { EmptyState, LoadError, Loading } from "@/components/query-state";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  type Delivery,
  DeliveryProblem,
  DeliveryStatus,
  type Webhook,
  WebhookService,
} from "@/gen/cmsy/v1/webhooks_pb";
import { formatDateTime, toDate } from "@/lib/format";
import { stateValue } from "@/lib/location-state";
import { useNoticeStore } from "@/stores/notices";
import { isPending, pollDelay } from "./poll-delay";
import { eventKey, useDeliveryStatus } from "./webhook-labels";

type ProblemKey =
  "status" | "timeout" | "name" | "address" | "tls" | "connection" | "off" | "secret" | "unknown";

const problems: Partial<Record<number, ProblemKey>> = {
  [DeliveryProblem.STATUS]: "status",
  [DeliveryProblem.TIMEOUT]: "timeout",
  [DeliveryProblem.NAME]: "name",
  [DeliveryProblem.ADDRESS_NOT_ALLOWED]: "address",
  [DeliveryProblem.TLS]: "tls",
  [DeliveryProblem.CONNECTION]: "connection",
  [DeliveryProblem.WEBHOOK_OFF]: "off",
  [DeliveryProblem.SECRET]: "secret",
};

/** What the user can do about a problem. */
function hintKey({ problem, responseStatus }: Delivery) {
  if (problem !== DeliveryProblem.STATUS) {
    return problems[problem] ?? "unknown";
  }
  if (responseStatus >= 300 && responseStatus < 400) {
    return "redirect";
  }
  if (responseStatus === 401 || responseStatus === 403) {
    return "refused";
  }
  if (responseStatus === 404) {
    return "notFound";
  }
  return responseStatus >= 500 ? "serverError" : "status";
}

function formatBody(body: string): string {
  try {
    return JSON.stringify(JSON.parse(body), null, 2);
  } catch {
    return body;
  }
}

function Problem({ delivery }: { delivery: Delivery }) {
  const { t } = useTranslation();

  return (
    <div className="space-y-0.5">
      <p className="font-medium text-destructive">
        {t(`deliveries.problem.${problems[delivery.problem] ?? "unknown"}`, {
          status: delivery.responseStatus,
        })}
      </p>
      <p className="text-muted-foreground">{t(`deliveries.hint.${hintKey(delivery)}`)}</p>
    </div>
  );
}

function Value({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-wrap gap-x-1">
      <dt className="text-muted-foreground">{label}:</dt>
      <dd className="min-w-0 wrap-anywhere">{children}</dd>
    </div>
  );
}

function DeliveryItem({
  delivery,
  offNoteId,
}: {
  delivery: Delivery;
  /** Set if the webhook is off: the ID of the text that says so. */
  offNoteId: string | undefined;
}) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const queryClient = useQueryClient();
  const show = useNoticeStore((state) => state.show);
  const status = useDeliveryStatus();
  const again = useMutation(WebhookService.method.sendAgain);
  const item = useRef<HTMLLIElement>(null);
  const titleId = useId();
  const { label, variant } = status(delivery.status);
  const created = toDate(delivery.createdAt);
  const lastAttempt = toDate(delivery.lastAttemptAt);
  const nextAttempt = toDate(delivery.nextAttemptAt);
  const time = created ? formatDateTime(created) : "";
  const pending = isPending(delivery);
  // A delivery that collects can have no event in the list yet.
  const test = delivery.events.length === 0 && delivery.status !== DeliveryStatus.COLLECTING;

  const send = async () => {
    try {
      await again.mutateAsync({ deliveryId: delivery.id });
      // The button goes away while the delivery waits.
      item.current?.focus();
      await queryClient.invalidateQueries();
      show(t("deliveries.againDone"));
    } catch (error) {
      const refused =
        ConnectError.from(error).code === Code.FailedPrecondition && !errorDetail(error);
      show(refused ? t("deliveries.againRefused") : errorText(error));
    }
  };

  return (
    <li ref={item} tabIndex={-1} aria-labelledby={titleId} className="space-y-2 p-3 text-sm">
      <div id={titleId} className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <Badge variant={variant}>{label}</Badge>
        {created && <time dateTime={created.toISOString()}>{time}</time>}
        {(test || delivery.eventCount > 0) && (
          <span className="wrap-anywhere">
            {test
              ? t("deliveries.test")
              : t("deliveries.events", {
                  count: delivery.eventCount,
                  kinds: delivery.events
                    .map((event) => t(`webhooks.event.${eventKey(event)}.name`))
                    .join(", "),
                })}
          </span>
        )}
      </div>
      <dl className="flex flex-wrap gap-x-4 gap-y-1">
        <Value label={t("deliveries.attempts")}>{delivery.attempts}</Value>
        {pending && nextAttempt && (
          <Value
            label={t(
              delivery.status === DeliveryStatus.COLLECTING
                ? "deliveries.sendsAt"
                : "deliveries.nextAttempt",
            )}
          >
            {formatDateTime(nextAttempt)}
          </Value>
        )}
        {lastAttempt && (
          <Value label={t("deliveries.lastAttempt")}>{formatDateTime(lastAttempt)}</Value>
        )}
        {lastAttempt && (
          <Value label={t("deliveries.answer")}>
            {[
              delivery.responseStatus > 0 &&
                t("deliveries.answerStatus", { status: delivery.responseStatus }),
              t("deliveries.answerTime", { ms: delivery.durationMs }),
            ]
              .filter(Boolean)
              .join(", ")}
          </Value>
        )}
        <Value label={t("deliveries.id")}>
          <code>{delivery.id}</code>
        </Value>
      </dl>
      {delivery.problem !== DeliveryProblem.UNSPECIFIED && <Problem delivery={delivery} />}
      <details>
        <summary className="w-fit cursor-pointer rounded-sm underline underline-offset-4">
          {t("deliveries.body")}
        </summary>
        {delivery.body ? (
          <section
            // A region that scrolls must be reachable with the keyboard.
            // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex
            tabIndex={0}
            aria-label={t("deliveries.bodyName", { time })}
            className="mt-2 max-h-80 overflow-auto rounded-lg bg-muted p-3"
          >
            <pre className="text-xs">{formatBody(delivery.body)}</pre>
          </section>
        ) : (
          <p className="mt-2 text-muted-foreground">{t("deliveries.bodyLater")}</p>
        )}
      </details>
      {!pending && (
        <Button
          variant="outline"
          size="sm"
          className="aria-disabled:opacity-50"
          disabled={offNoteId !== undefined || again.isPending}
          focusableWhenDisabled
          aria-label={t("deliveries.againName", { time })}
          aria-describedby={offNoteId}
          onClick={() => void send()}
        >
          {t("deliveries.again")}
        </Button>
      )}
    </li>
  );
}

function List({ webhook }: { webhook: Webhook }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const queryClient = useQueryClient();
  const show = useNoticeStore((state) => state.show);
  const status = useDeliveryStatus();
  const test = useMutation(WebhookService.method.sendTestWebhook);
  const navigate = useNavigate();
  const location = useLocation();
  const [params] = useSearchParams();
  const offNoteId = useId();
  const page = params.get("page") ?? "";
  // The earlier pages, for "Previous page".
  const earlier = stateValue(location.state, "back");
  const back = Array.isArray(earlier) ? earlier.map(String) : [];
  const off = !webhook.settings?.enabled;

  // The query does not load while the tab is hidden.
  const list = useQuery(
    WebhookService.method.listDeliveries,
    { webhookId: webhook.id, pageToken: page },
    {
      placeholderData: keepPreviousData,
      refetchInterval: (query) => pollDelay(query.state.data?.deliveries ?? []),
    },
  );
  const webhooks = useQuery(WebhookService.method.listWebhooks);
  const { refetch } = webhooks;

  // A finished delivery can change the webhook: 410 turns it off.
  const states = list.data?.deliveries.map((delivery) => delivery.status).join();
  const seen = useRef(states);
  useEffect(() => {
    if (seen.current !== states) {
      if (seen.current !== undefined) {
        void refetch();
      }
      seen.current = states;
    }
  }, [states, refetch]);

  const turn = (token: string, tokens: string[]) => {
    const next = new URLSearchParams(params);
    if (token) {
      next.set("page", token);
    } else {
      next.delete("page");
    }
    void navigate({ search: next.toString() }, { state: { back: tokens } });
  };

  const sendTest = async () => {
    try {
      await test.mutateAsync({ id: webhook.id });
      if (page) {
        turn("", []);
      }
      await queryClient.invalidateQueries();
      show(t("webhooks.testSent"));
    } catch (error) {
      show(errorText(error));
    }
  };

  const content = () => {
    if (!list.data) {
      return list.isError ? <LoadError error={list.error} onRetry={list.refetch} /> : <Loading />;
    }
    const { deliveries, nextPageToken } = list.data;
    const newest = deliveries[0];
    return (
      <>
        {/* Screen readers hear when the newest delivery changes. */}
        <p aria-live="polite" className="sr-only">
          {newest && !page && t("deliveries.newest", { status: status(newest.status).label })}
        </p>
        {deliveries.length === 0 ? (
          <EmptyState title={t("deliveries.emptyTitle")} text={t("deliveries.emptyText")} />
        ) : (
          <ol aria-label={t("deliveries.list")} className="divide-y rounded-lg border">
            {deliveries.map((delivery) => (
              <DeliveryItem
                key={delivery.id}
                delivery={delivery}
                offNoteId={off ? offNoteId : undefined}
              />
            ))}
          </ol>
        )}
        <Pager
          previous={page !== ""}
          next={nextPageToken !== ""}
          busy={list.isPlaceholderData}
          onPrevious={() => turn(back.at(-1) ?? "", back.slice(0, -1))}
          onNext={() => turn(nextPageToken, [...back, page])}
        />
      </>
    );
  };

  return (
    <div className="space-y-4">
      {off && (
        <Alert role="note">
          <AlertDescription id={offNoteId}>
            {webhook.gone && <p>{t("webhooks.goneHelp")}</p>}
            <p>{t("deliveries.off")}</p>
          </AlertDescription>
        </Alert>
      )}
      <Button
        variant="outline"
        disabled={test.isPending}
        focusableWhenDisabled
        onClick={() => void sendTest()}
      >
        {t("webhooks.test")}
      </Button>
      {content()}
    </div>
  );
}

export function DeliveriesView() {
  const { t } = useTranslation();
  const { webhook: id } = useParams();
  const webhooks = useQuery(WebhookService.method.listWebhooks);
  const webhook = webhooks.data?.webhooks.find((item) => item.id === id);

  const content = () => {
    if (webhook) {
      return (
        <>
          <PageHeading title={t("deliveries.title", { name: webhook.settings?.name ?? "" })}>
            {t("deliveries.lead")}
          </PageHeading>
          <List key={webhook.id} webhook={webhook} />
        </>
      );
    }
    if (webhooks.isError && !webhooks.isFetching) {
      return <LoadError error={webhooks.error} onRetry={webhooks.refetch} />;
    }
    // A new webhook can be missing in old data of the cache.
    if (webhooks.isFetching) {
      return <Loading />;
    }
    return (
      <PageHeading title={t("deliveries.unknownTitle")}>{t("deliveries.unknownText")}</PageHeading>
    );
  };

  return (
    <div className="space-y-6">
      <Link
        to=".."
        relative="path"
        className="inline-block rounded-sm text-sm underline underline-offset-4"
      >
        {t("deliveries.back")}
      </Link>
      {content()}
    </div>
  );
}
