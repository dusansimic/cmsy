/** The dialogs of publish, unpublish, send back and delete. */
import { callUnaryMethod, useQuery, useTransport } from "@connectrpc/connect-query";
import { type ReactNode, useEffect, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { errorDetail } from "@/api/errors";
import { useScope } from "@/api/scope-context";
import { useErrorText } from "@/api/use-error-text";
import { BusyIcon } from "@/components/busy-icon";
import { DialogButtons, ModalDialog, type ReturnFocus } from "@/components/dialogs";
import { LoadError, Loading } from "@/components/query-state";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Textarea } from "@/components/ui/textarea";
import {
  EntryService,
  type EntrySummary,
  type EntryUse,
  type FieldError as ServerError,
} from "@/gen/cmsy/v1/entries_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import type { ContentType } from "@/gen/cmsy/v1/schema_pb";
import { homePath } from "@/lib/paths";
import { useNoticeStore } from "@/stores/notices";
import type { EntryStore } from "./entry-store";
import { useEntryTitle } from "./entry-status";
import { errorKey, errorTop } from "./blocks";
import { useProblemText } from "./block-names";
import { getValue } from "./values";
import { publishedLocales } from "./model";

interface Props {
  store: EntryStore;
  types: ContentType[];
  onClose: () => void;
  returnFocus: ReturnFocus;
  /** After a change of the entry. */
  onDone: (message: string) => void;
}

/** A link to an entry of any type, in a new tab. */
function EntryLink({ entry, types }: { entry: EntrySummary; types: ContentType[] }) {
  const home = homePath(useScope());
  const entryTitle = useEntryTitle();
  const type = types.find((item) => item.id === entry.typeId);

  return type ? (
    <a
      href={`${home}/content/${type.name}/${entry.id}`}
      target="_blank"
      rel="noreferrer"
      className="underline underline-offset-4"
    >
      {entryTitle(entry)}
    </a>
  ) : (
    entryTitle(entry)
  );
}

/** Runs an action of a dialog and keeps its error. */
function useAction(store: EntryStore, onClose: () => void) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const show = useNoticeStore((state) => state.show);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();

  const run = async (action: Parameters<EntryStore["act"]>[0], done: () => void) => {
    setBusy(true);
    setError(undefined);
    try {
      const result = await store.act(action);
      if (result === "done") {
        done();
      } else {
        show(t(result === "changed" ? "entry.changedBeforeAction" : "entry.saveFirst"));
        onClose();
      }
    } catch (cause) {
      if (errorDetail(cause)?.reason === ErrorReason.ENTRY_CHANGED) {
        // The new version is in the form. The user decides again.
        await store.reload().catch(() => {});
        show(t("entry.changedBeforeAction"));
        onClose();
      } else {
        setError(cause);
      }
    } finally {
      setBusy(false);
    }
  };

  return {
    busy,
    error,
    run,
    alert: error !== undefined && (
      <Alert variant="destructive">
        <AlertDescription>{errorText(error)}</AlertDescription>
      </Alert>
    ),
  };
}

function Submit({
  busy,
  disabled,
  destructive,
  children,
  onClick,
}: {
  busy: boolean;
  disabled?: boolean;
  destructive?: boolean;
  children: ReactNode;
  onClick: () => void;
}) {
  return (
    <Button
      type="button"
      variant={destructive ? "destructive" : "default"}
      disabled={busy || disabled}
      focusableWhenDisabled
      className="aria-disabled:opacity-50"
      onClick={onClick}
    >
      {busy && <BusyIcon />}
      {children}
    </Button>
  );
}

function Checkbox({
  checked,
  disabled,
  onChange,
  children,
}: {
  checked: boolean;
  disabled?: boolean;
  onChange: (checked: boolean) => void;
  children: ReactNode;
}) {
  return (
    <label className="flex items-center gap-2 text-sm">
      <input
        type="checkbox"
        className="size-4 accent-primary"
        checked={checked}
        disabled={disabled}
        onChange={(event) => onChange(event.target.checked)}
      />
      {children}
    </label>
  );
}

interface PublishProps extends Props {
  type: ContentType;
  localeName: (code: string) => string;
  /** Closes the dialog and goes to the field. All errors show at the fields. */
  onProblem: (problem: ServerError, all: ServerError[]) => void;
}

export function PublishDialog(props: PublishProps) {
  const { store, type, types, localeName, onClose, returnFocus, onDone, onProblem } = props;
  const { t } = useTranslation();
  const show = useNoticeStore((state) => state.show);
  const problemText = useProblemText(store.getState().context.types ?? types);
  const action = useAction(store, onClose);
  const transport = useTransport();
  const entry = store.getState().entry!;
  const locales = Object.keys(store.getState().server.locales);
  const check = useQuery(EntryService.method.checkEntry, { id: entry.id }, { gcTime: 0 });
  const [unselected, setUnselected] = useState<string[]>([]);

  // Somebody saved after the form loaded the entry.
  const stale = check.data !== undefined && check.data.revision !== entry.revision;
  useEffect(() => {
    if (stale) {
      // The message comes after the reload, which can show its own message.
      void store
        .reload()
        .catch(() => {})
        .finally(() => show(t("publish.changedMeanwhile")));
      onClose();
    }
  }, [stale, store, show, t, onClose]);

  const refused = errorDetail(action.error)?.fieldErrors;
  const problems = refused?.length ? refused : (check.data?.errors ?? []);
  const of = (locale: string) => problems.filter((problem) => problem.locale === locale);
  const translated = type.fields.some((field) => !field.hidden && field.translated);
  const selected = locales.filter((code) => of(code).length === 0 && !unselected.includes(code));
  const blocked = of("").length > 0 || (translated && selected.length === 0);

  const list = (items: ServerError[]) => (
    <ul className="space-y-1 pl-6 text-sm">
      {items.map((problem) => {
        // For a problem inside a block, this is the blocks field of the entry.
        const top = errorTop(problem);
        const field = type.fields.find((item) => item.id === top);
        const value = getValue(store.getState().values, problem.locale, top);
        return (
          <li key={errorKey(problem)}>
            <button
              type="button"
              className="text-left text-destructive underline underline-offset-4"
              onClick={() => onProblem(problem, problems)}
            >
              {problemText(problem, field, value)}
            </button>
          </li>
        );
      })}
    </ul>
  );

  const content = () => {
    if (!check.data) {
      return check.isError ? (
        <LoadError error={check.error} onRetry={check.refetch} />
      ) : (
        <Loading />
      );
    }
    const targets = check.data.unpublishedTargets;
    return (
      <>
        {of("").length > 0 && (
          <div className="space-y-1">
            <p className="text-sm font-medium">{t("publish.problems")}</p>
            {translated && <p className="text-sm">{t("publish.sharedProblems")}</p>}
            {list(of(""))}
          </div>
        )}
        {translated && (
          <fieldset className="space-y-2">
            <legend className="mb-2 text-sm font-medium">{t("publish.languages")}</legend>
            {locales.map((code) => (
              <div key={code} className="space-y-1">
                <Checkbox
                  checked={selected.includes(code)}
                  disabled={of(code).length > 0}
                  onChange={(checked) =>
                    setUnselected(
                      checked ? unselected.filter((c) => c !== code) : [...unselected, code],
                    )
                  }
                >
                  {localeName(code)}
                </Checkbox>
                {of(code).length > 0 && list(of(code))}
              </div>
            ))}
            {selected.length === 0 && (
              <p className="text-sm text-muted-foreground">{t("publish.noLanguage")}</p>
            )}
          </fieldset>
        )}
        {translated && <p className="text-sm">{t("publish.sharedText")}</p>}
        {targets.length > 0 && (
          <Alert>
            <AlertTitle>{t("publish.unpublishedTitle")}</AlertTitle>
            <AlertDescription>
              <p>{t("publish.unpublishedText")}</p>
              <ul className="list-disc pl-5">
                {targets.map((target) => (
                  <li key={target.id}>
                    <EntryLink entry={target} types={types} />
                  </li>
                ))}
              </ul>
            </AlertDescription>
          </Alert>
        )}
      </>
    );
  };

  return (
    <ModalDialog title={t("publish.title")} onClose={onClose} returnFocus={returnFocus}>
      <div className="space-y-4">
        {content()}
        {action.alert}
        <DialogButtons onCancel={onClose}>
          <Submit
            busy={action.busy}
            disabled={!check.data || stale || blocked}
            onClick={() =>
              void action.run(
                async (current) =>
                  (
                    await callUnaryMethod(transport, EntryService.method.publishEntry, {
                      id: current.id,
                      revision: current.revision,
                      locales: translated ? selected : [],
                    })
                  ).entry,
                () => onDone(t("publish.done")),
              )
            }
          >
            {t("publish.confirm")}
          </Submit>
        </DialogButtons>
      </div>
    </ModalDialog>
  );
}

export function UnpublishDialog(props: Props & { localeName: (code: string) => string }) {
  const { store, onClose, returnFocus, onDone, localeName } = props;
  const { t } = useTranslation();
  const action = useAction(store, onClose);
  const transport = useTransport();
  const locales = publishedLocales(store.getState().entry);
  const [unselected, setUnselected] = useState<string[]>([]);
  const selected = locales.filter((code) => !unselected.includes(code));

  return (
    <ModalDialog
      title={t("unpublish.title")}
      description={locales.length > 0 ? t("unpublish.text") : t("unpublish.all")}
      onClose={onClose}
      returnFocus={returnFocus}
    >
      <div className="space-y-4">
        {locales.length > 0 && (
          <fieldset className="space-y-2">
            <legend className="mb-2 text-sm font-medium">{t("unpublish.languages")}</legend>
            {locales.map((code) => (
              <Checkbox
                key={code}
                checked={selected.includes(code)}
                onChange={(checked) =>
                  setUnselected(
                    checked ? unselected.filter((c) => c !== code) : [...unselected, code],
                  )
                }
              >
                {localeName(code)}
              </Checkbox>
            ))}
          </fieldset>
        )}
        {action.alert}
        <DialogButtons onCancel={onClose}>
          <Submit
            busy={action.busy}
            destructive
            disabled={locales.length > 0 && selected.length === 0}
            onClick={() => {
              // For example, somebody published a language in the meantime, or
              // a hidden language is published.
              let stays = false;
              void action.run(
                async (current) => {
                  const { entry } = await callUnaryMethod(
                    transport,
                    EntryService.method.unpublishEntry,
                    // Only what the dialog shows, so empty for no languages.
                    { id: current.id, revision: current.revision, locales: selected },
                  );
                  stays =
                    entry?.published !== undefined &&
                    (selected.length === locales.length ||
                      publishedLocales(entry).some((code) => !locales.includes(code)));
                  return entry;
                },
                () => onDone(t(stays ? "unpublish.otherStays" : "unpublish.done")),
              );
            }}
          >
            {t("unpublish.confirm")}
          </Submit>
        </DialogButtons>
      </div>
    </ModalDialog>
  );
}

export function SendBackDialog({ store, onClose, returnFocus, onDone }: Props) {
  const { t } = useTranslation();
  const id = useId();
  const action = useAction(store, onClose);
  const transport = useTransport();
  const [note, setNote] = useState("");
  const [empty, setEmpty] = useState(false);

  return (
    <ModalDialog
      title={t("sendBack.title")}
      description={t("sendBack.text")}
      onClose={onClose}
      returnFocus={returnFocus}
    >
      <div className="space-y-4">
        <Field data-invalid={empty || undefined}>
          <FieldLabel htmlFor={id}>{t("sendBack.note")}</FieldLabel>
          <Textarea
            id={id}
            maxLength={1000}
            value={note}
            aria-invalid={empty || undefined}
            aria-describedby={empty ? `${id}-error` : `${id}-help`}
            onChange={(event) => {
              setNote(event.target.value);
              setEmpty(false);
            }}
          />
          <FieldDescription id={`${id}-help`}>{t("sendBack.noteHelp")}</FieldDescription>
          {empty && <FieldError id={`${id}-error`}>{t("validation.required")}</FieldError>}
        </Field>
        {action.alert}
        <DialogButtons onCancel={onClose}>
          <Submit
            busy={action.busy}
            onClick={() => {
              if (!note.trim()) {
                setEmpty(true);
                document.getElementById(id)?.focus();
                return;
              }
              void action.run(
                async (current) =>
                  (
                    await callUnaryMethod(transport, EntryService.method.sendBack, {
                      id: current.id,
                      revision: current.revision,
                      note: note.trim(),
                    })
                  ).entry,
                () => onDone(t("sendBack.done")),
              );
            }}
          >
            {t("sendBack.confirm")}
          </Submit>
        </DialogButtons>
      </div>
    </ModalDialog>
  );
}

export function DeleteDialog(props: Props & { onDeleted: () => void }) {
  const { store, types, onClose, returnFocus, onDeleted } = props;
  const { t } = useTranslation();
  const errorText = useErrorText();
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [uses, setUses] = useState<{ uses: EntryUse[]; total: bigint }>();
  const entry = store.getState().entry!;

  const remove = async () => {
    setBusy(true);
    setError(undefined);
    try {
      await store.alone((current) =>
        callUnaryMethod(transport, EntryService.method.deleteEntry, {
          id: current.id,
          revision: current.revision,
          // The server refuses if the website shows an entry that the user
          // saw as not published.
          published: entry.published !== undefined,
        }),
      );
      onDeleted();
      return;
    } catch (cause) {
      const reason = errorDetail(cause)?.reason;
      try {
        if (reason === ErrorReason.ENTRY_IN_USE) {
          setUses(
            await callUnaryMethod(transport, EntryService.method.listEntryUses, {
              id: entry.id,
            }),
          );
        } else {
          if (reason === ErrorReason.ENTRY_CHANGED) {
            await store.reload();
          }
          setError(cause);
        }
      } catch {
        setError(cause);
      }
    }
    setBusy(false);
  };

  return (
    <ModalDialog
      title={t("entry.deleteTitle")}
      description={
        <>
          {t("entry.deleteText")} {entry.published && t("entry.deletePublished")}
        </>
      }
      onClose={onClose}
      returnFocus={returnFocus}
    >
      <div className="space-y-4">
        {uses && (
          <Alert variant="destructive">
            <AlertTitle>{t("entry.usedTitle", { count: Number(uses.total) })}</AlertTitle>
            <AlertDescription>
              <p>{t("entry.usedText")}</p>
              <ul className="list-disc pl-5">
                {uses.uses.map((use) => (
                  <li key={`${use.entry?.id}/${use.fieldLabel}`}>
                    {use.entry && <EntryLink entry={use.entry} types={types} />}
                    {": "}
                    {t("entry.usedField", { field: use.fieldLabel })}
                    {", "}
                    {[
                      use.inDraft && t("entry.usedDraft"),
                      use.inPublished && t("entry.usedPublished"),
                    ]
                      .filter(Boolean)
                      .join(", ")}
                  </li>
                ))}
              </ul>
            </AlertDescription>
          </Alert>
        )}
        {error !== undefined && (
          <Alert variant="destructive">
            <AlertDescription>{errorText(error)}</AlertDescription>
          </Alert>
        )}
        <DialogButtons onCancel={onClose}>
          <Submit
            busy={busy}
            disabled={uses !== undefined}
            destructive
            onClick={() => void remove()}
          >
            {t("entry.deleteConfirm")}
          </Submit>
        </DialogButtons>
      </div>
    </ModalDialog>
  );
}
