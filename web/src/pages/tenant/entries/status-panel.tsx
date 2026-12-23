import { callUnaryMethod, useTransport } from "@connectrpc/connect-query";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { useQueryClient } from "@tanstack/react-query";
import { cn } from "cn";
import { ExternalLink } from "lucide-react";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { errorDetail } from "@/api/errors";
import { useErrorText } from "@/api/use-error-text";
import { BusyIcon } from "@/components/busy-icon";
import { returnFocusTo } from "@/components/dialogs";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { EntryService, EntryStatus, type FieldError } from "@/gen/cmsy/v1/entries_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import type { ContentType } from "@/gen/cmsy/v1/schema_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { formatDateTime, toDate } from "@/lib/format";
import { useNoticeStore } from "@/stores/notices";
import { useMe } from "../../shared/me";
import { DeleteDialog, PublishDialog, SendBackDialog, UnpublishDialog } from "./action-dialogs";
import type { EntryState, EntryStore } from "./entry-store";
import { StatusBadge } from "./entry-status";
import { isTranslatedType, localeState, previewLink } from "./model";

interface Props {
  store: EntryStore;
  state: EntryState;
  types: ContentType[];
  /** The language on the screen. Empty for a type without translated fields. */
  locale: string;
  localeName: (code: string) => string;
  onProblem: (problem: FieldError, all: FieldError[]) => void;
  onDeleted: () => void;
}

type Open = { dialog: "publish" | "unpublish" | "sendBack" | "delete"; button: HTMLElement };

export function StatusPanel(props: Props) {
  const { store, state, types, locale, localeName, onProblem, onDeleted } = props;
  const { t } = useTranslation();
  const errorText = useErrorText();
  const queryClient = useQueryClient();
  const transport = useTransport();
  const show = useNoticeStore((s) => s.show);
  const { user } = useMe();
  const heading = useId();
  const [open, setOpen] = useState<Open>();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<unknown>();
  const { entry, context, values } = state;
  const { type } = context;
  const translated = isTranslatedType(type);
  const editor = user?.role === Role.EDITOR || user?.role === Role.ADMIN;
  const readyDate = toDate(entry?.readyAt);
  const readyBy =
    entry?.ready && readyDate
      ? t("entry.readyBy", {
          name: entry.readyByName || t("queue.someone"),
          time: formatDateTime(readyDate),
        })
      : "";
  // The first save of a writer removes the mark. The line then keeps its place,
  // so that the buttons below do not move during a click.
  const [lastReadyBy, setLastReadyBy] = useState("");
  if (!editor && readyBy && readyBy !== lastReadyBy) {
    setLastReadyBy(readyBy);
  }
  const preview = previewLink(type, values, locale, entry?.id);

  const line = (label: string, time: Timestamp | undefined, name: string) => {
    const date = toDate(time);
    if (!date) {
      return null;
    }
    const when = formatDateTime(date);
    return (
      <div>
        <dt className="text-muted-foreground">{label}</dt>
        <dd className="wrap-anywhere">{name ? t("entry.by", { time: when, name }) : when}</dd>
      </div>
    );
  };

  const done = (message: string) => {
    setOpen(undefined);
    setFailure(undefined);
    show(message);
    // The counts and the lists changed.
    void queryClient.invalidateQueries();
  };

  const setReady = async (ready: boolean) => {
    setBusy(true);
    setFailure(undefined);
    try {
      const result = await store.act(
        async (current) =>
          (
            await callUnaryMethod(transport, EntryService.method.setReady, {
              id: current.id,
              revision: current.revision,
              ready,
            })
          ).entry,
      );
      if (result === "done") {
        done(t(ready ? "entry.markedReady" : "entry.unmarked"));
      } else {
        show(t(result === "changed" ? "entry.changedBeforeAction" : "entry.saveFirst"));
      }
    } catch (error) {
      if (errorDetail(error)?.reason === ErrorReason.ENTRY_CHANGED) {
        await store.reload().catch(() => {});
        show(t("entry.changedBeforeAction"));
      } else {
        setFailure(error);
      }
    } finally {
      setBusy(false);
    }
  };

  /**
   * Opens a dialog about the saved draft. It stays closed if the save brought
   * changes of another user: the editor looks at them first.
   */
  const openForDraft = async (dialog: "publish" | "sendBack", button: HTMLElement) => {
    setBusy(true);
    if (!(await store.flush())) {
      show(t("entry.saveFirst"));
    } else if (store.unseen()) {
      show(t("entry.changedBeforeAction"));
    } else {
      setOpen({ dialog, button });
    }
    setBusy(false);
  };

  const dialog = () => {
    if (!open) {
      return null;
    }
    const common = {
      store,
      types,
      onClose: () => setOpen(undefined),
      returnFocus: returnFocusTo(open.button),
      onDone: done,
    };
    switch (open.dialog) {
      case "publish":
        return (
          <PublishDialog
            {...common}
            type={type}
            localeName={localeName}
            onProblem={(problem, all) => {
              setOpen(undefined);
              onProblem(problem, all);
            }}
          />
        );
      case "unpublish":
        return <UnpublishDialog {...common} localeName={localeName} />;
      case "sendBack":
        return <SendBackDialog {...common} />;
      case "delete":
      default:
        return <DeleteDialog {...common} onDeleted={onDeleted} />;
    }
  };

  const button = (name: Open["dialog"], label: string, variant: "outline" | "destructive") => (
    <Button
      variant={variant}
      onClick={(event) => setOpen({ dialog: name, button: event.currentTarget })}
    >
      {label}
    </Button>
  );

  const action = (ready: boolean, label: string) => (
    <Button
      variant="outline"
      disabled={busy}
      focusableWhenDisabled
      onClick={() => void setReady(ready)}
    >
      {busy && <BusyIcon />}
      {label}
    </Button>
  );

  return (
    <section aria-labelledby={heading} className="space-y-4 rounded-xl border p-4 text-sm">
      <h2 id={heading} className="text-base font-medium">
        {t("entry.status")}
      </h2>
      {entry ? (
        <>
          <StatusBadge status={entry.status} ready={entry.ready} />
          {(readyBy || lastReadyBy) && (
            <p className={cn("wrap-anywhere text-muted-foreground", !readyBy && "invisible")}>
              {readyBy || lastReadyBy}
            </p>
          )}
        </>
      ) : (
        <p className="text-muted-foreground">{t("entry.notSavedYet")}</p>
      )}
      {translated && (
        <dl className="space-y-1">
          <dt className="sr-only">{t("entry.languages")}</dt>
          {context.locales.map(({ code }) => (
            <dd key={code} className="flex flex-wrap justify-between gap-x-2">
              <span className="wrap-anywhere">{localeName(code)}</span>
              <span className="text-muted-foreground">
                {t(`entry.state.${localeState(entry, values, code)}`)}
              </span>
            </dd>
          ))}
        </dl>
      )}
      {entry && (
        <dl className="space-y-2">
          {line(t("entry.updated"), entry.updatedAt, entry.updatedByName)}
          {line(t("entry.created"), entry.createdAt, entry.createdByName)}
          {line(t("entry.firstPublished"), entry.firstPublishedAt, "")}
        </dl>
      )}
      {preview &&
        ("url" in preview ? (
          <a
            href={preview.url}
            target="_blank"
            rel="noopener noreferrer"
            className={buttonVariants({ variant: "outline", className: "w-full" })}
          >
            <ExternalLink aria-hidden="true" />
            {t("entry.preview")}
            <span className="sr-only">{t("entry.previewNewTab")}</span>
          </a>
        ) : (
          <p className="text-muted-foreground">
            {preview.missing === "slug"
              ? t("entry.previewMissingSlug")
              : preview.missing === "locale"
                ? t("entry.previewMissingLocale")
                : t("entry.previewMissingEntry")}
          </p>
        ))}
      {failure !== undefined && (
        <Alert variant="destructive">
          <AlertDescription>{errorText(failure)}</AlertDescription>
        </Alert>
      )}
      {entry && (
        <fieldset className="flex min-w-0 flex-col gap-2">
          <legend className="sr-only">{t("entry.actions")}</legend>
          {editor && (
            <Button
              disabled={busy}
              focusableWhenDisabled
              onClick={(event) => void openForDraft("publish", event.currentTarget)}
            >
              {t("entry.publish")}
            </Button>
          )}
          {entry.ready
            ? action(false, t("entry.removeMark"))
            : entry.status !== EntryStatus.PUBLISHED && action(true, t("entry.markReady"))}
          {editor && entry.ready && (
            <Button
              variant="outline"
              disabled={busy}
              focusableWhenDisabled
              onClick={(event) => void openForDraft("sendBack", event.currentTarget)}
            >
              {t("entry.sendBack")}
            </Button>
          )}
          {editor && entry.published && button("unpublish", t("entry.unpublish"), "outline")}
          {(editor || !entry.firstPublishedAt) &&
            button("delete", t("entry.delete"), "destructive")}
        </fieldset>
      )}
      {dialog()}
    </section>
  );
}
