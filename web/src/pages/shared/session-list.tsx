import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { ConfirmDialog, returnFocusTo } from "@/components/dialogs";
import { EmptyState } from "@/components/query-state";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import type { Session } from "@/gen/cmsy/v1/types_pb";
import { parseDevice } from "@/lib/device";
import { formatAgo, formatDateTime, toDate } from "@/lib/format";

interface Props {
  sessions: Session[];
  /** The text of the dialog before the session ends. */
  endText: (session: Session, device: string) => string;
  onEnd: (session: Session) => Promise<unknown>;
}

export function useDeviceName() {
  const { t } = useTranslation();

  return (userAgent: string) => {
    const device = parseDevice(userAgent);
    return device ? t("sessions.device", device) : userAgent || t("sessions.unknownDevice");
  };
}

export function SessionList({ sessions, endText, onEnd }: Props) {
  const { t } = useTranslation();
  const deviceName = useDeviceName();
  const [ending, setEnding] = useState<{ session: Session; button: HTMLElement }>();
  // Gets the focus after a session ends. It stays also without sessions, and it
  // is inside the dialog of the list.
  const listId = useId();

  return (
    <div id={listId} tabIndex={-1} className="rounded-lg">
      {sessions.length === 0 && <EmptyState title={t("sessions.empty")} />}
      <ul className="divide-y rounded-lg border empty:hidden">
        {sessions.map((session) => {
          const device = deviceName(session.userAgent);
          const lastUsed = toDate(session.lastUsedAt);
          const created = toDate(session.createdAt);
          return (
            <li key={session.id} className="flex items-center justify-between gap-3 p-3">
              <div className="min-w-0 space-y-0.5">
                <p className="flex flex-wrap items-center gap-2 font-medium wrap-anywhere">
                  {device}
                  {session.current && <Badge variant="secondary">{t("sessions.current")}</Badge>}
                </p>
                <p className="text-sm wrap-anywhere text-muted-foreground">
                  {[
                    session.ip,
                    lastUsed && t("sessions.lastUsed", { time: formatAgo(lastUsed) }),
                    created && t("sessions.created", { time: formatDateTime(created) }),
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </p>
              </div>
              <Button
                variant="outline"
                size="sm"
                aria-label={t("sessions.endName", { device })}
                onClick={(event) => setEnding({ session, button: event.currentTarget })}
              >
                {t("sessions.end")}
              </Button>
            </li>
          );
        })}
      </ul>
      {ending && (
        <ConfirmDialog
          title={t("sessions.endTitle")}
          description={endText(ending.session, deviceName(ending.session.userAgent))}
          confirmLabel={t("sessions.end")}
          onConfirm={() => onEnd(ending.session)}
          onClose={() => setEnding(undefined)}
          returnFocus={returnFocusTo(ending.button, `[id="${listId}"]`)}
        />
      )}
    </div>
  );
}
