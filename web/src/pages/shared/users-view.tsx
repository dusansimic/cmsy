import { useMutation, useQuery } from "@connectrpc/connect-query";
import { keepPreviousData, useQueryClient } from "@tanstack/react-query";
import { MoreHorizontal } from "lucide-react";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { useErrorText } from "@/api/use-error-text";
import { DataTable } from "@/components/data-table";
import { returnFocusTo } from "@/components/dialogs";
import { EmptyState, LoadError, Loading } from "@/components/query-state";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Label } from "@/components/ui/label";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { type User, UserStatus } from "@/gen/cmsy/v1/types_pb";
import { UserService } from "@/gen/cmsy/v1/users_pb";
import { formatAgo, toDate } from "@/lib/format";
import { useLabels } from "@/lib/labels";
import { useNoticeStore } from "@/stores/notices";
import { useMe } from "./me";
import { UserName } from "./user-name";
import { InviteButton, InviteList } from "./invites";
import {
  ApproveDialog,
  ChangeRoleDialog,
  DisableDialog,
  displayName,
  RejectDialog,
  ResetLinkDialog,
  SessionsDialog,
} from "./user-dialogs";

type Action = "approve" | "reject" | "role" | "reset" | "sessions" | "disable";

const dialogs = {
  approve: ApproveDialog,
  reject: RejectDialog,
  role: ChangeRoleDialog,
  reset: ResetLinkDialog,
  sessions: SessionsDialog,
  disable: DisableDialog,
};

const filters = [UserStatus.PENDING, UserStatus.ACTIVE, UserStatus.DISABLED, UserStatus.REJECTED];

const rank = (user: User) => (user.status === UserStatus.PENDING ? 0 : 1);

/** Waiting users first, then by name. */
function sortUsers(users: User[]): User[] {
  return users.toSorted(
    (a, b) => rank(a) - rank(b) || displayName(a).localeCompare(displayName(b)),
  );
}

interface Selected {
  action: Action;
  user: User;
  button: HTMLElement;
}

function RowActions({ user, onSelect }: { user: User; onSelect: (selected: Selected) => void }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const queryClient = useQueryClient();
  const show = useNoticeStore((state) => state.show);
  const { user: me } = useMe();
  const enable = useMutation(UserService.method.enableUser);
  const [trigger, setTrigger] = useState<HTMLButtonElement | null>(null);
  const name = displayName(user);

  if (user.status === UserStatus.PENDING) {
    return (
      <div className="flex flex-wrap justify-end gap-2">
        <Button
          size="sm"
          aria-label={t("users.approveName", { name })}
          onClick={(event) => onSelect({ action: "approve", user, button: event.currentTarget })}
        >
          {t("users.approve")}
        </Button>
        <Button
          size="sm"
          variant="outline"
          aria-label={t("users.rejectName", { name })}
          onClick={(event) => onSelect({ action: "reject", user, button: event.currentTarget })}
        >
          {t("users.reject")}
        </Button>
      </div>
    );
  }

  const active = user.status === UserStatus.ACTIVE;
  const disabled = user.status === UserStatus.DISABLED;
  const item = (action: Action, label: string, destructive = false) => (
    <DropdownMenuItem
      variant={destructive ? "destructive" : "default"}
      onClick={() => trigger && onSelect({ action, user, button: trigger })}
    >
      {label}
    </DropdownMenuItem>
  );
  const enableUser = async () => {
    try {
      await enable.mutateAsync({ userId: user.id });
      await queryClient.invalidateQueries();
      show(t("users.done.enabled", { name }));
    } catch (error) {
      show(errorText(error));
    }
  };

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        ref={setTrigger}
        render={<Button variant="ghost" size="icon" />}
        aria-label={t("users.actionsFor", { name })}
      >
        <MoreHorizontal aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-auto min-w-48">
        {user.status === UserStatus.REJECTED && item("approve", t("users.approve"))}
        {(active || disabled) && item("role", t("users.changeRole"))}
        {/* An own password changes on the profile page, with the old one. */}
        {active && user.id !== me?.id && item("reset", t("users.resetLink"))}
        {(active || disabled) && item("sessions", t("users.sessions"))}
        {disabled && (
          <DropdownMenuItem onClick={() => void enableUser()}>{t("users.enable")}</DropdownMenuItem>
        )}
        {active && item("disable", t("users.disable"), true)}
        {active && item("reject", t("users.reject"), true)}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/**
 * The users and invites of one tenant. Tenant administrators and the deployment
 * administrator use it; the scope decides which account acts.
 */
export function UsersView() {
  const { t } = useTranslation();
  const labels = useLabels();
  const queryClient = useQueryClient();
  const [status, setStatus] = useState<UserStatus>(UserStatus.UNSPECIFIED);
  const users = useQuery(
    UserService.method.listUsers,
    { status },
    { placeholderData: keepPreviousData },
  );
  const [selected, setSelected] = useState<Selected>();
  const filterId = useId();

  const content = () => {
    if (!users.data) {
      return users.isError ? (
        <LoadError error={users.error} onRetry={users.refetch} />
      ) : (
        <Loading />
      );
    }
    if (users.data.users.length === 0) {
      return status === UserStatus.UNSPECIFIED ? (
        <EmptyState title={t("users.emptyTitle")} text={t("users.emptyText")} />
      ) : (
        <EmptyState title={t("users.emptyFiltered")} />
      );
    }
    return (
      <DataTable
        label={t("users.title")}
        rows={sortUsers(users.data.users)}
        rowKey={(user) => user.id}
        columns={[
          { header: t("users.name") },
          { header: t("fields.role") },
          { header: t("users.status") },
          { header: t("users.lastLogin") },
          { header: t("users.actions"), hideHeader: true, className: "text-right" },
        ]}
        renderCells={(user) => {
          const last = toDate(user.lastLoginAt);
          return [
            <UserName key="name" user={user} />,
            labels.role(user.role),
            <Badge
              key="status"
              variant={user.status === UserStatus.PENDING ? "default" : "outline"}
            >
              {labels.status(user.status)}
            </Badge>,
            last ? formatAgo(last) : t("users.never"),
            <div key="actions" data-user={user.id}>
              <RowActions user={user} onSelect={setSelected} />
            </div>,
          ];
        }}
      />
    );
  };

  const Selected = selected && dialogs[selected.action];

  return (
    <div className="space-y-8">
      <div className="space-y-4">
        <div className="flex flex-wrap items-end justify-between gap-3">
          <div className="space-y-1.5">
            <Label htmlFor={filterId}>{t("users.filter")}</Label>
            <NativeSelect
              id={filterId}
              value={String(status)}
              onChange={(event) =>
                setStatus(
                  filters.find((value) => String(value) === event.target.value) ??
                    UserStatus.UNSPECIFIED,
                )
              }
            >
              <NativeSelectOption value={String(UserStatus.UNSPECIFIED)}>
                {t("users.filterAll")}
              </NativeSelectOption>
              {filters.map((value) => (
                <NativeSelectOption key={value} value={String(value)}>
                  {labels.status(value)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
          <InviteButton />
        </div>
        {content()}
      </div>
      <InviteList />
      {selected && Selected && (
        <Selected
          key={`${selected.action}/${selected.user.id}`}
          user={selected.user}
          onDone={() => queryClient.invalidateQueries()}
          onClose={() => setSelected(undefined)}
          returnFocus={returnFocusTo(selected.button, `[data-user="${selected.user.id}"] button`)}
        />
      )}
    </div>
  );
}
