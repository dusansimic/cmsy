import { useInfiniteQuery } from "@connectrpc/connect-query";
import { useRef } from "react";
import { useTranslation } from "react-i18next";
import { PageHeading } from "@/components/page-heading";
import { EmptyState, LoadError, Loading } from "@/components/query-state";
import { Button } from "@/components/ui/button";
import { ActorKind, type AuditEvent, AuditService } from "@/gen/cmsy/v1/audit_pb";
import { formatDateTime, toDate } from "@/lib/format";

/** A sentence for one event. It starts with the actor. */
function useEventText() {
  const { t } = useTranslation();

  const role = (name = "") => {
    switch (name) {
      case "writer":
        return t("roles.writer");
      case "editor":
        return t("roles.editor");
      case "admin":
        return t("roles.admin");
      case "deployment_admin":
        return t("roles.deploymentAdmin");
      default:
        return name;
    }
  };

  return ({ action, details }: AuditEvent): string => {
    const values = {
      code: details.code ?? "",
      type: details.type ?? "",
      maxTypes: details.max_content_types ?? "",
      maxFields: details.max_fields ?? "",
      maxBlockTypes: details.max_block_types ?? "",
      email: details.email ?? "",
      name: details.name ?? "",
      slug: details.slug ?? "",
      role: role(details.role),
      oldRole: role(details.old_role ?? details.role),
      oldEmail: details.old_email ?? "",
      removedConnections: details.removed_connections ?? "0",
    };
    switch (action) {
      case "setup.completed":
        return t("audit.actions.setup_completed");
      case "user.login":
        return t("audit.actions.user_login");
      case "user.password_changed":
        return t("audit.actions.user_password_changed");
      case "user.password_reset":
        return t("audit.actions.user_password_reset");
      case "user.password_reset_created":
        return t("audit.actions.user_password_reset_created", values);
      case "invite.created":
        return t("audit.actions.invite_created", values);
      case "invite.revoked":
        return t("audit.actions.invite_revoked", values);
      case "invite.accepted":
        return t("audit.actions.invite_accepted");
      case "user.approved":
        return t("audit.actions.user_approved", values);
      case "user.rejected":
        return t("audit.actions.user_rejected", values);
      case "user.disabled":
        return t("audit.actions.user_disabled", values);
      case "user.enabled":
        return t("audit.actions.user_enabled", values);
      case "user.role_changed":
        return t("audit.actions.user_role_changed", values);
      case "user.access_requested":
        return t("audit.actions.user_access_requested");
      case "user.access_request_removed":
        return t("audit.actions.user_access_request_removed", values);
      case "user.email_changed":
        return t("audit.actions.user_email_changed", values);
      case "user.provider_linked":
        return t("audit.actions.user_provider_linked");
      case "user.provider_unlinked":
        return t("audit.actions.user_provider_unlinked");
      case "provider.saved":
        // The detail is set only when the issuer changed.
        return details.removed_connections
          ? t("audit.actions.provider_saved_disconnected", values)
          : t("audit.actions.provider_saved");
      case "provider.deleted":
        return t("audit.actions.provider_deleted", values);
      case "tenant.created":
        return t("audit.actions.tenant_created", values);
      case "tenant.renamed":
        return t("audit.actions.tenant_renamed", values);
      case "tenant.deleted":
        return t("audit.actions.tenant_deleted", values);
      case "tenant.limits_changed":
        return t(
          details.max_block_types
            ? "audit.actions.tenant_limits_changed_blocks"
            : "audit.actions.tenant_limits_changed",
          values,
        );
      case "content_type.created":
        return t("audit.actions.content_type_created", values);
      case "content_type.changed":
        return t("audit.actions.content_type_changed", values);
      case "content_type.deleted":
        return t("audit.actions.content_type_deleted", values);
      case "locale.added":
        return t("audit.actions.locale_added", values);
      case "locale.changed":
        return t("audit.actions.locale_changed", values);
      case "locale.deleted":
        return t("audit.actions.locale_deleted", values);
      case "asset.replaced":
        return t("audit.actions.asset_replaced", values);
      case "asset.deleted":
        return t("audit.actions.asset_deleted", values);
      case "api_token.created":
        return t("audit.actions.api_token_created", values);
      case "api_token.deleted":
        return t("audit.actions.api_token_deleted", values);
      case "webhook.created":
        return t("audit.actions.webhook_created", values);
      case "webhook.updated":
        return t("audit.actions.webhook_updated", values);
      case "webhook.deleted":
        return t("audit.actions.webhook_deleted", values);
      case "webhook.secret_replaced":
        return t("audit.actions.webhook_secret_replaced", values);
      default:
        return t("audit.actions.unknown", { action });
    }
  };
}

function Events({ events }: { events: AuditEvent[] }) {
  const { t } = useTranslation();
  const eventText = useEventText();

  const actor = (event: AuditEvent) => {
    if (event.actorKind === ActorKind.SYSTEM) {
      return t("audit.system");
    }
    const name = event.actorName || t("audit.unknownActor");
    return event.actorKind === ActorKind.DEPLOYMENT_ADMIN
      ? t("audit.byDeployment", { name })
      : name;
  };

  return (
    <ol className="divide-y rounded-lg border">
      {events.map((event) => {
        const date = toDate(event.createdAt);
        return (
          <li key={event.id} className="p-3 sm:flex sm:justify-between sm:gap-4">
            <p className="wrap-anywhere">
              <span className="font-medium">{actor(event)}</span> {eventText(event)}
            </p>
            {date && (
              <time
                dateTime={date.toISOString()}
                className="shrink-0 text-sm text-muted-foreground"
              >
                {formatDateTime(date)}
              </time>
            )}
          </li>
        );
      })}
    </ol>
  );
}

/** The log of the tenant of the scope, or of the installation. */
export function AuditPage() {
  const { t } = useTranslation();
  const log = useInfiniteQuery(
    AuditService.method.listAuditEvents,
    { pageToken: "" },
    { pageParamKey: "pageToken", getNextPageParam: (last) => last.nextPageToken || undefined },
  );
  const list = useRef<HTMLDivElement>(null);
  const events = log.data?.pages.flatMap((page) => page.events);

  const more = async () => {
    const result = await log.fetchNextPage();
    // The button goes away after the last page.
    if (!result.hasNextPage) {
      list.current?.focus();
    }
  };

  const content = () => {
    if (!events) {
      return log.isError ? <LoadError error={log.error} onRetry={log.refetch} /> : <Loading />;
    }
    if (events.length === 0) {
      return <EmptyState title={t("audit.emptyTitle")} text={t("audit.emptyText")} />;
    }
    return (
      <>
        <div ref={list} tabIndex={-1} className="rounded-lg">
          <Events events={events} />
        </div>
        {/* Screen readers hear the new number after "Load more". */}
        <p aria-live="polite" className="sr-only">
          {t("audit.loaded", { count: events.length })}
        </p>
        {log.isFetchNextPageError && <LoadError error={log.error} onRetry={more} />}
        {log.hasNextPage && (
          <Button
            variant="outline"
            disabled={log.isFetchingNextPage}
            focusableWhenDisabled
            onClick={() => void more()}
          >
            {t("audit.more")}
          </Button>
        )}
      </>
    );
  };

  return (
    <div className="space-y-6">
      <PageHeading title={t("audit.title")}>{t("audit.lead")}</PageHeading>
      {content()}
    </div>
  );
}
