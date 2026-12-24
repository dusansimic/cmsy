/** The webhooks of the tenant of the scope. */
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { MoreHorizontal } from "lucide-react";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import { useErrorText } from "@/api/use-error-text";
import { DataTable } from "@/components/data-table";
import { ConfirmDialog, returnFocusTo } from "@/components/dialogs";
import { EmptyState, LoadError, Loading } from "@/components/query-state";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { type Webhook, WebhookService } from "@/gen/cmsy/v1/webhooks_pb";
import { formatDateTime, toDate } from "@/lib/format";
import { useNoticeStore } from "@/stores/notices";
import { SecretDialog } from "./secret-dialog";
import { WebhookDialog } from "./webhook-dialog";
import { useDeliveryStatus } from "./webhook-labels";

type Action = "edit" | "test" | "secret" | "delete";

interface Selected {
  action: Action;
  webhook: Webhook;
  button: HTMLElement;
}

const nameOf = (webhook: Webhook) => webhook.settings?.name ?? "";

/** Only the host: the path of an address can have a secret part. */
const hostOf = (webhook: Webhook) => URL.parse(webhook.settings?.url ?? "")?.host ?? "";

/** The menu button of a row gets the focus, also if the row is a new one. */
const focusOf = (webhook: string, button: HTMLElement) =>
  returnFocusTo(button, `[data-webhook="${webhook}"] button`);

function RowActions({
  webhook,
  onSelect,
}: {
  webhook: Webhook;
  onSelect: (selected: Selected) => void;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [trigger, setTrigger] = useState<HTMLButtonElement | null>(null);
  const item = (action: Action, label: string, destructive = false) => (
    <DropdownMenuItem
      variant={destructive ? "destructive" : "default"}
      onClick={() => trigger && onSelect({ action, webhook, button: trigger })}
    >
      {label}
    </DropdownMenuItem>
  );

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        ref={setTrigger}
        render={<Button variant="ghost" size="icon" />}
        aria-label={t("users.actionsFor", { name: nameOf(webhook) })}
      >
        <MoreHorizontal aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-auto min-w-48">
        <DropdownMenuItem onClick={() => void navigate(webhook.id)}>
          {t("webhooks.deliveries")}
        </DropdownMenuItem>
        {item("edit", t("webhooks.edit"))}
        {item("test", t("webhooks.test"))}
        {item("secret", t("webhooks.newSecret"))}
        {item("delete", t("webhooks.delete"), true)}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function Webhooks({
  webhooks,
  onSelect,
}: {
  webhooks: Webhook[];
  onSelect: (selected: Selected) => void;
}) {
  const { t } = useTranslation();
  const status = useDeliveryStatus();

  if (webhooks.length === 0) {
    return <EmptyState title={t("webhooks.emptyTitle")} text={t("webhooks.emptyText")} />;
  }
  return (
    <DataTable
      label={t("webhooks.title")}
      rows={webhooks}
      rowKey={(webhook) => webhook.id}
      columns={[
        { header: t("webhooks.name") },
        { header: t("webhooks.host") },
        { header: t("webhooks.state") },
        { header: t("webhooks.lastResult") },
        { header: t("users.actions"), hideHeader: true, className: "text-right" },
      ]}
      renderCells={(webhook) => {
        const last = webhook.lastStatus ? status(webhook.lastStatus) : undefined;
        const at = toDate(webhook.lastAt);
        return [
          <Link key="name" to={webhook.id} className="rounded-sm underline underline-offset-4">
            {nameOf(webhook)}
          </Link>,
          hostOf(webhook),
          <span key="state">
            <Badge variant={webhook.settings?.enabled ? "secondary" : "outline"}>
              {webhook.settings?.enabled ? t("webhooks.on") : t("webhooks.off")}
            </Badge>
            {webhook.gone && <span className="block text-destructive">{t("webhooks.gone")}</span>}
          </span>,
          last ? (
            <span key="last">
              <Badge variant={last.variant}>{last.label}</Badge>
              {at && <span className="block text-muted-foreground">{formatDateTime(at)}</span>}
            </span>
          ) : (
            t("webhooks.noResult")
          ),
          <div key="actions" data-webhook={webhook.id}>
            <RowActions webhook={webhook} onSelect={onSelect} />
          </div>,
        ];
      }}
    />
  );
}

export function WebhooksView() {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const show = useNoticeStore((state) => state.show);
  const list = useQuery(WebhookService.method.listWebhooks);
  const test = useMutation(WebhookService.method.sendTestWebhook);
  const replace = useMutation(WebhookService.method.replaceWebhookSecret);
  const remove = useMutation(WebhookService.method.deleteWebhook);
  const [adding, setAdding] = useState<HTMLElement>();
  const [selected, setSelected] = useState<Selected>();
  /** A new secret. It is only in this state. */
  const [secret, setSecret] = useState<{ name: string; value: string; button: HTMLElement }>();
  const createId = useId();

  const sendTest = async (webhook: Webhook) => {
    try {
      await test.mutateAsync({ id: webhook.id });
      await queryClient.invalidateQueries();
      show(t("webhooks.testSent"));
      await navigate(webhook.id);
    } catch (error) {
      show(errorText(error));
    }
  };

  const select = (next: Selected) => {
    if (next.action === "test") {
      void sendTest(next.webhook);
      return;
    }
    setSelected(next);
  };

  const close = () => setSelected(undefined);

  const dialog = () => {
    if (!selected) {
      return null;
    }
    const { action, webhook, button } = selected;
    const name = nameOf(webhook);
    if (action === "edit") {
      return (
        <WebhookDialog
          webhook={webhook}
          onClose={close}
          returnFocus={focusOf(webhook.id, button)}
        />
      );
    }
    if (action === "secret") {
      return (
        <ConfirmDialog
          title={t("webhooks.replaceTitle", { name })}
          description={t("webhooks.replaceText")}
          confirmLabel={t("webhooks.replace")}
          destructive={false}
          onConfirm={async () => {
            const answer = await replace.mutateAsync({ id: webhook.id });
            setSecret({ name, value: answer.secret, button });
            // The answer stays in the mutation without this.
            replace.reset();
          }}
          onClose={close}
          returnFocus={focusOf(webhook.id, button)}
        />
      );
    }
    return (
      <ConfirmDialog
        title={t("webhooks.deleteTitle", { name })}
        description={t("webhooks.deleteText")}
        confirmLabel={t("webhooks.delete")}
        onConfirm={async () => {
          await remove.mutateAsync({ id: webhook.id });
          await queryClient.invalidateQueries();
          show(t("webhooks.deleted", { name }));
        }}
        onClose={close}
        returnFocus={returnFocusTo(button, `[id="${createId}"]`)}
      />
    );
  };

  if (!list.data) {
    return list.isError ? <LoadError error={list.error} onRetry={list.refetch} /> : <Loading />;
  }
  return (
    <div className="space-y-6">
      <Button id={createId} onClick={(event) => setAdding(event.currentTarget)}>
        {t("webhooks.create")}
      </Button>
      <Webhooks webhooks={list.data.webhooks} onSelect={select} />
      {adding && (
        <WebhookDialog onClose={() => setAdding(undefined)} returnFocus={returnFocusTo(adding)} />
      )}
      {dialog()}
      {secret && (
        <SecretDialog
          title={t("webhooks.secretTitle", { name: secret.name })}
          description={t("webhooks.secretOnce")}
          label={t("webhooks.secretLabel")}
          secret={secret.value}
          onClose={() => setSecret(undefined)}
          returnFocus={returnFocusTo(secret.button, `[id="${createId}"]`)}
        />
      )}
    </div>
  );
}
