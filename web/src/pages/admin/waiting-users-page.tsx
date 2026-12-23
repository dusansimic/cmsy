import { useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ScopeProvider } from "@/api/scope-provider";
import { DataTable } from "@/components/data-table";
import { returnFocusTo } from "@/components/dialogs";
import { PageHeading } from "@/components/page-heading";
import { EmptyState, LoadError, Loading } from "@/components/query-state";
import { Button } from "@/components/ui/button";
import { TenantService, type WaitingUser } from "@/gen/cmsy/v1/tenants_pb";
import type { User } from "@/gen/cmsy/v1/types_pb";
import { formatAgo, toDate } from "@/lib/format";
import { ApproveDialog, displayName, RejectDialog } from "../shared/user-dialogs";
import { UserName } from "../shared/user-name";

interface Selected {
  action: "approve" | "reject";
  user: User;
  tenant: string;
  button: HTMLElement;
}

export function WaitingUsersPage() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const waiting = useQuery(TenantService.method.listWaitingUsers);
  const [selected, setSelected] = useState<Selected>();

  const button = (action: Selected["action"], { user, tenantSlug }: WaitingUser) =>
    user && (
      <Button
        size="sm"
        variant={action === "approve" ? "default" : "outline"}
        aria-label={t(action === "approve" ? "users.approveName" : "users.rejectName", {
          name: displayName(user),
        })}
        onClick={(event) =>
          setSelected({ action, user, tenant: tenantSlug, button: event.currentTarget })
        }
      >
        {t(action === "approve" ? "users.approve" : "users.reject")}
      </Button>
    );

  const content = () => {
    if (!waiting.data) {
      return waiting.isError ? (
        <LoadError error={waiting.error} onRetry={waiting.refetch} />
      ) : (
        <Loading />
      );
    }
    if (waiting.data.users.length === 0) {
      return <EmptyState title={t("waitingUsers.emptyTitle")} text={t("waitingUsers.emptyText")} />;
    }
    return (
      <DataTable
        label={t("waitingUsers.title")}
        rows={waiting.data.users}
        rowKey={(row) => row.user?.id ?? ""}
        columns={[
          { header: t("users.name") },
          { header: t("waitingUsers.tenant") },
          { header: t("tenants.waiting") },
          { header: t("users.actions"), hideHeader: true, className: "text-right" },
        ]}
        renderCells={(row) => {
          const created = toDate(row.user?.createdAt);
          return [
            row.user && <UserName key="name" user={row.user} />,
            <Link
              key="tenant"
              to={`/admin/tenants/${row.tenantSlug}/users`}
              className="rounded-sm underline underline-offset-4"
            >
              {row.tenantName}
            </Link>,
            created && formatAgo(created),
            <div key="actions" className="flex flex-wrap justify-end gap-2">
              {button("approve", row)}
              {button("reject", row)}
            </div>,
          ];
        }}
      />
    );
  };

  const Dialog = selected?.action === "reject" ? RejectDialog : ApproveDialog;

  return (
    <div className="space-y-6">
      <PageHeading title={t("waitingUsers.title")}>{t("waitingUsers.lead")}</PageHeading>
      {content()}
      {selected && (
        // The calls of the dialog are for the tenant of the user.
        <ScopeProvider deployment tenant={selected.tenant}>
          <Dialog
            key={`${selected.action}/${selected.user.id}`}
            user={selected.user}
            // The list of this page is in the cache of the deployment.
            onDone={() => queryClient.invalidateQueries()}
            onClose={() => setSelected(undefined)}
            returnFocus={returnFocusTo(selected.button)}
          />
        </ScopeProvider>
      )}
    </div>
  );
}
