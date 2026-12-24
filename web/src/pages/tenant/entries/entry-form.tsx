import type { JsonValue } from "@bufbuild/protobuf";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Link,
  useBeforeUnload,
  useBlocker,
  useLocation,
  useNavigate,
  useSearchParams,
} from "react-router";
import { useStore } from "zustand";
import { useScope } from "@/api/scope-context";
import { useErrorText } from "@/api/use-error-text";
import { PageHeading } from "@/components/page-heading";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { ConfirmDialog, returnFocusTo } from "@/components/dialogs";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useQueryClient } from "@tanstack/react-query";
import { EntryStatus, type FieldError } from "@/gen/cmsy/v1/entries_pb";
import { type ContentType, ContentTypeKind, type Field } from "@/gen/cmsy/v1/schema_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { formatDateTime, toDate } from "@/lib/format";
import { stateValue } from "@/lib/location-state";
import { homePath, loginPath } from "@/lib/paths";
import { useNoticeStore } from "@/stores/notices";
import { useMe } from "../../shared/me";
import { isRunning, type UploadStore } from "../media/upload-store";
import { useUploads } from "../media/use-uploads";
import { errorKey, errorTop, findBlock, valueKey } from "./blocks";
import { BlocksFormContext, createBlocksUi, openKey, setOpen } from "./blocks-context";
import { choiceKey, ConflictDialog } from "./conflict-dialog";
import {
  type EntryState,
  type EntryStore,
  errorValue,
  isBlockError,
  type Rejected,
} from "./entry-store";
import { StatusBadge, useEntryTitle } from "./entry-status";
import { FieldControl } from "./field-control";
import { blockId, controlId, focusWhenReady } from "./focus";
import { localeState, publishedLocales, visibleFields } from "./model";
import { StatusPanel } from "./status-panel";
import { dropUnsaved, keepUnsaved, setOpenForm, type UnsavedKey } from "./unsaved";
import { equal, fieldKey, getValue } from "./values";

/** "Saved" is announced only this often, so that it does not disturb. */
const announceEveryMs = 30_000;

/**
 * Shows one of two texts, and always has the room of the longer one. A save can
 * change the text, and then nothing below it moves.
 */
function OneOf({ first, texts }: { first: boolean; texts: [string, string] }) {
  return (
    <span className="grid *:col-start-1 *:row-start-1">
      <span className={first ? undefined : "invisible"}>{texts[0]}</span>
      <span className={first ? "invisible" : undefined}>{texts[1]}</span>
    </span>
  );
}

/** The state of the save, on the screen and for screen readers. */
function SaveBar({
  state,
  onRetry,
  onShowError,
}: {
  state: EntryState;
  onRetry: () => void;
  onShowError: () => void;
}) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const { save } = state;
  const [spoken, setSpoken] = useState({ save, text: "", at: 0, failed: false });

  let text: string = state.entry ? t("entry.allSaved") : t("entry.notCreated");
  if (save.kind === "saving") {
    text = t("entry.saving");
  } else if (save.kind === "edited") {
    text = t("entry.edited");
  } else if (save.kind === "saved") {
    text = t("entry.saved", {
      time: new Intl.DateTimeFormat(undefined, { timeStyle: "short" }).format(save.at),
    });
  } else if (save.kind === "failed") {
    text =
      save.problem === "error"
        ? t("entry.notSavedReason", { reason: errorText(save.error) })
        : `${t("entry.notSaved")} ${t(save.problem === "gone" ? "entry.gone" : "entry.fieldErrors")}`;
  }

  if (spoken.save !== save) {
    if (save.kind === "failed") {
      setSpoken({ save, text, at: spoken.at, failed: true });
    } else if (
      save.kind === "saved" &&
      (spoken.failed || save.at.getTime() - spoken.at > announceEveryMs)
    ) {
      setSpoken({ save, text, at: save.at.getTime(), failed: false });
    } else {
      setSpoken({ ...spoken, save });
    }
  }

  return (
    <div
      className={
        "sticky top-0 z-10 flex min-h-11 flex-wrap items-center gap-2 border-b bg-background py-2 text-sm"
      }
    >
      <p
        data-testid="save-state"
        className={save.kind === "failed" ? "text-destructive" : "text-muted-foreground"}
      >
        {text}
      </p>
      {save.kind === "failed" && save.problem === "error" && (
        <Button variant="outline" size="sm" onClick={onRetry}>
          {t("entry.saveAgain")}
        </Button>
      )}
      {save.kind === "failed" && save.problem === "fields" && (
        <Button variant="outline" size="sm" onClick={onShowError}>
          {t("entry.showError")}
        </Button>
      )}
      <p aria-live="polite" className="sr-only">
        {spoken.text}
      </p>
    </div>
  );
}

/** Puts the files of finished uploads into their fields, while the form is open. */
function useFieldUploads(store: EntryStore, uploads: UploadStore) {
  useEffect(() => {
    const apply = () => {
      const list = uploads.getState().uploads;
      for (const { id } of store.getState().uploads) {
        const upload = list.find((item) => item.id === id);
        if (!upload) {
          store.dropUpload(id);
        } else if (upload.state === "done") {
          store.takeUpload(id, upload.asset!);
        }
      }
    };
    apply();
    return uploads.subscribe(apply);
  }, [store, uploads]);
}

/**
 * Saves before the user leaves, and asks if that is not possible, or if files
 * for a field still upload.
 */
function useLeaveGuard(
  store: EntryStore,
  uploads: UploadStore,
  discardedRef: { current: boolean },
) {
  const scope = useScope();
  const uploading = useCallback(() => {
    const list = uploads.getState().uploads;
    return store
      .getState()
      .uploads.some(({ id }) => list.some((item) => item.id === id && isRunning(item)));
  }, [store, uploads]);
  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) =>
      !discardedRef.current &&
      (store.dirty() || uploading()) &&
      currentLocation.pathname !== nextLocation.pathname &&
      // The session ended, so the edits cannot be saved now. They are kept.
      nextLocation.pathname !== loginPath(scope) &&
      stateValue(nextLocation.state, "keepFocus") !== true,
  );
  const current = useRef(blocker);
  useEffect(() => {
    current.current = blocker;
  });
  const [asking, setAsking] = useState<"saving" | "failed" | "uploads">();

  useEffect(() => {
    if (blocker.state !== "blocked") {
      return undefined;
    }
    let active = true;
    const slow = setTimeout(() => setAsking("saving"), 1000);
    void store.flush().then((saved) => {
      clearTimeout(slow);
      if (!active) {
        return;
      }
      if (store.getState().conflicts.length > 0) {
        current.current.reset?.();
      } else if (saved && !store.dirty()) {
        if (uploading()) {
          setAsking("uploads");
        } else {
          current.current.proceed?.();
        }
      } else {
        setAsking("failed");
      }
    });
    return () => {
      active = false;
      clearTimeout(slow);
      setAsking(undefined);
    };
  }, [blocker.state, store, uploading]);

  const leave = async () => {
    if (asking === "uploads") {
      // An upload can have ended while the question was open.
      await store.flush();
    } else {
      discardedRef.current = true;
    }
    current.current.proceed?.();
  };

  useBeforeUnload((event) => {
    if (store.dirty()) {
      event.preventDefault();
    }
  });

  return { blocker, asking: blocker.state === "blocked" ? asking : undefined, leave };
}

interface Props {
  store: EntryStore;
  types: ContentType[];
  /** The name in the address. */
  typeName: string;
  /** "new", the ID of the entry, or undefined for a single type. */
  entryParam: string | undefined;
  unsavedKey: Omit<UnsavedKey, "entry">;
  /** What to tell if edits that were not saved came back. */
  restored: ReturnType<EntryStore["restore"]> | undefined;
}

export function EntryForm(props: Props) {
  const { store, types, typeName, entryParam, unsavedKey, restored } = props;
  const state = useStore(store);
  const { entry, context, values, versions, rejected, conflicts } = state;
  const { type, locales } = context;
  const { t } = useTranslation();
  const entryTitle = useEntryTitle();
  const show = useNoticeStore((s) => s.show);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const location = useLocation();
  const { user } = useMe();
  const home = homePath(useScope());
  const listPath = `${home}/content/${typeName}`;
  const single = type.kind === ContentTypeKind.SINGLE;
  const [params] = useSearchParams();
  const defaultLocale = locales[0]?.code ?? "";
  const [chosen, setChosen] = useState(() => params.get("lang") ?? defaultLocale);
  const tab = locales.some((locale) => locale.code === chosen) ? chosen : defaultLocale;
  const [checked, setChecked] = useState<Record<string, Rejected>>({});
  // The questions that the user wants to decide later.
  const [later, setLater] = useState<string[]>([]);
  const [removing, setRemoving] = useState<{ code: string; button: HTMLElement }>();
  const discarded = useRef(false);
  const { store: uploads } = useUploads();
  useFieldUploads(store, uploads);
  const { blocker, asking, leave } = useLeaveGuard(store, uploads, discarded);

  const fields = visibleFields(type);
  const translated = fields.filter((field) => field.translated);
  const shared = fields.filter((field) => !field.translated);
  const writer = user?.role === Role.WRITER;
  // The first save of a writer removes the ready mark. The warning then keeps
  // its place, because a click can be in progress.
  const [wasReady, setWasReady] = useState(false);
  if (writer && entry?.ready && !wasReady) {
    setWasReady(true);
  }
  const [startedNew] = useState(entryParam === "new");

  const localeName = useCallback(
    (code: string) => {
      const locale = locales.find((item) => item.code === code);
      return locale?.name ?? code;
    },
    [locales],
  );

  const restoredShown = useRef(false);
  useEffect(() => {
    const key = () => ({ ...unsavedKey, entry: single ? "" : (store.getState().entry?.id ?? "") });
    discarded.current = false;
    dropUnsaved(key());
    if (restored && !restoredShown.current) {
      restoredShown.current = true;
      show(t(`entry.${restored}`));
    }
    store.resume();
    // The network is back: save again what failed.
    const online = () => {
      const { save } = store.getState();
      if (save.kind === "failed" && save.problem === "error") {
        void store.flush();
      }
    };
    window.addEventListener("online", online);
    const forget = setOpenForm({
      save: async () => !store.dirty() || ((await store.flush()) && !store.dirty()),
      discard: () => {
        discarded.current = true;
        store.pause();
      },
    });
    return () => {
      window.removeEventListener("online", online);
      forget();
      store.pause();
      const unsaved = discarded.current ? undefined : store.unsaved();
      if (unsaved) {
        show(t(keepUnsaved(key(), unsaved) ? "entry.kept" : "entry.lost"));
      }
    };
  }, [store, single, restored, unsavedKey, show, t]);

  // A new entry gets its address after the first save. The form stays.
  const created = entryParam === "new" ? entry?.id : undefined;
  useEffect(() => {
    if (created && blocker.state === "unblocked") {
      void navigate(`${listPath}/${created}${location.search}`, {
        replace: true,
        state: { keepFocus: true, created },
        preventScrollReset: true,
      });
    }
  }, [created, blocker.state, navigate, listPath, location.search]);

  const titleField = fields.find((field) => field.name === type.titleField);
  const titleValue =
    titleField && getValue(values, titleField.translated ? defaultLocale : "", titleField.id);
  const typed = typeof titleValue === "string" ? titleValue : "";
  // The heading of a new entry does not depend on the first save, which would
  // move the form.
  const title = single
    ? type.label
    : !entry || startedNew
      ? typed || t("entries.newTitle", { type: type.label })
      : entryTitle({ id: entry.id, title: typed });

  const blockTypes = context.types;
  const [blocksUi] = useState(createBlocksUi);
  const tabName = localeName(tab);
  const blocksForm = useMemo(
    () => ({
      store,
      uploads,
      ui: blocksUi,
      types: blockTypes ?? [],
      tab: { code: tab, name: tabName },
    }),
    [store, uploads, blocksUi, blockTypes, tab, tabName],
  );

  /** Shows the value with the problem, and opens the blocks on the way. */
  const goTo = (error: FieldError) => {
    const { locale, fieldId } = error;
    if (locale) {
      setChosen(locale);
    }
    const now = store.getState().values;
    const path = error.blockId
      ? findBlock(getValue(now, locale, errorTop(error)), error.blockId)
      : undefined;
    let id = controlId(locale, fieldId);
    if (path) {
      setOpen(
        blocksUi,
        path.map((block) => openKey(locale, block.id)),
        true,
      );
      // A problem of the block itself has no control.
      id = isBlockError(error, blockTypes ?? [], now)
        ? blockId(locale, error.blockId)
        : controlId(locale, fieldId, error.blockId);
    }
    focusWhenReady(() => document.getElementById(id));
  };

  const showErrors = (problem: FieldError, all: FieldError[]) => {
    setChecked(
      Object.fromEntries(
        all.map((error) => [errorKey(error), { error, value: errorValue(values, error) }]),
      ),
    );
    goTo(problem);
  };

  const errorOf = (locale: string, fieldId: string) => {
    const key = fieldKey(locale, fieldId);
    const value = getValue(values, locale, fieldId);
    const found = rejected[key] ?? checked[key];
    return found && equal(found.value, value) ? found.error : undefined;
  };

  /** The problems inside the blocks of a field, which still hold. */
  const blockErrors = (locale: string, fieldId: string) => {
    const found = Object.values({ ...checked, ...rejected })
      .filter(
        ({ error, value }) =>
          error.blockId &&
          error.locale === locale &&
          errorTop(error) === fieldId &&
          equal(value, errorValue(values, error)),
      )
      .map(({ error }) => error);
    return found.length > 0 ? found : undefined;
  };

  const startUploads = (locale: string, field: Field, files: File[]) => {
    const ids = uploads.add(files);
    store.expectUploads(
      locale,
      field.id,
      ids.map((id, index) => ({ id, name: files[index]!.name })),
    );
    return ids;
  };

  const control = (field: Field, locale: string) => {
    const key = fieldKey(locale, field.id);
    // These controls show the value as it is. A new start would close their
    // dialog, and the user would lose the search text or the focus.
    const kind = field.settings.case;
    const keeps = kind === "relation" || kind === "media" || kind === "blocks";
    const version = keeps ? "" : `${versions[key] ?? 0}:${versions[fieldKey(locale, "")] ?? 0}`;
    return (
      <FieldControl
        // A replaced value or another kind starts the control again.
        key={`${key}:${field.settings.case}:${version}`}
        field={field}
        locale={locale}
        value={getValue(values, locale, field.id)}
        error={errorOf(locale, field.id)}
        blockErrors={kind === "blocks" ? blockErrors(locale, field.id) : undefined}
        type={type}
        types={types}
        related={state.related}
        assets={state.assets}
        formLocale={{ code: locale || tab, name: localeName(locale || tab) }}
        onChange={(value: JsonValue | null) => store.change(locale, field.id, value)}
        onSelect={(found) => store.addRelated(found)}
        onSelectAsset={(asset) => store.addAsset(asset)}
        uploads={state.uploads
          .filter(
            (upload) => upload.locale === locale && upload.fieldId === field.id && !upload.block,
          )
          .map((upload) => upload.id)}
        notTaken={state.notTaken}
        onUpload={(files) => startUploads(locale, field, files)}
        registerEditor={(insert) => store.registerEditor(valueKey(locale, field.id), insert)}
        onRemakeSlug={() => store.remakeSlug(locale, field.id)}
      />
    );
  };

  const panel = (code: string) => {
    const name = localeName(code);
    if (!values.locales[code]) {
      return (
        <div className="space-y-3 rounded-xl border border-dashed p-4">
          <p className="text-sm">{t("entry.notTranslated", { language: name })}</p>
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" onClick={() => store.addLocale(code)}>
              {t("entry.addEmpty")}
            </Button>
            {locales
              .filter((locale) => values.locales[locale.code])
              .map((locale) => (
                <Button
                  key={locale.code}
                  variant="outline"
                  onClick={() => store.addLocale(code, locale.code)}
                >
                  {t("entry.copyFrom", { language: locale.name })}
                </Button>
              ))}
          </div>
        </div>
      );
    }
    const published = publishedLocales(entry).includes(code);
    const lastOne = Object.keys(values.locales).length < 2;
    const reason = published ? t("entry.removePublished") : lastOne ? t("entry.removeLast") : "";
    return (
      <div className="space-y-5">
        {translated.map((field) => control(field, code))}
        <div className="space-y-1">
          <Button
            variant="ghost"
            size="sm"
            disabled={reason !== ""}
            focusableWhenDisabled
            className="aria-disabled:opacity-50"
            aria-describedby={reason ? `remove-${code}` : undefined}
            onClick={(event) => setRemoving({ code, button: event.currentTarget })}
          >
            {t("entry.removeTranslation", { language: name })}
          </Button>
          {reason && (
            <p id={`remove-${code}`} className="text-sm text-muted-foreground">
              {reason}
            </p>
          )}
        </div>
      </div>
    );
  };

  const firstError = () => {
    const [found] = Object.values(rejected);
    if (found) {
      goTo(found.error);
    }
  };

  const deleted = async () => {
    discarded.current = true;
    store.pause();
    await navigate(single ? home : listPath, { replace: true });
    await queryClient.invalidateQueries();
    show(t("entry.deleted"));
  };

  const noteAt = toDate(entry?.reviewNoteAt);

  const hasErrors = (locale: string, fieldId: string) =>
    Boolean(errorOf(locale, fieldId) ?? blockErrors(locale, fieldId));

  return (
    <div className="space-y-6">
      <div className="space-y-3">
        <Link
          to={single ? home : listPath}
          className="inline-block rounded-sm text-sm underline underline-offset-4"
        >
          {single ? t("entries.backHome") : t("entries.back", { type: type.label })}
        </Link>
        <PageHeading title={title} />
        {/* A new entry has the room of the badge, so that the first save moves nothing. */}
        <div className={entry ? undefined : "invisible"}>
          <StatusBadge status={entry?.status ?? EntryStatus.DRAFT} ready={entry?.ready} />
        </div>
      </div>
      {entry?.reviewNote && (
        <Alert>
          <AlertTitle className="wrap-anywhere">
            {t("entry.noteTitle", {
              name: entry.reviewNoteByName || t("queue.someone"),
              time: noteAt ? formatDateTime(noteAt) : "",
            })}
          </AlertTitle>
          <AlertDescription className="whitespace-pre-wrap wrap-anywhere">
            {entry.reviewNote}
          </AlertDescription>
        </Alert>
      )}
      {wasReady && (
        <Alert>
          <AlertTitle>
            <OneOf
              first={entry?.ready === true}
              texts={[t("entry.readyWarningTitle"), t("entry.unmarkedTitle")]}
            />
          </AlertTitle>
          <AlertDescription>
            <OneOf
              first={entry?.ready === true}
              texts={[t("entry.readyWarning"), t("entry.unmarkedText")]}
            />
          </AlertDescription>
        </Alert>
      )}
      {state.notTaken.length > 0 && (
        <Alert variant="destructive">
          <AlertDescription className="space-y-2">
            <p className="wrap-anywhere">
              {t("media.field.notTaken", {
                names: state.notTaken.map((item) => item.name).join(", "),
              })}
            </p>
            <Button variant="outline" size="sm" onClick={() => store.clearNotTaken()}>
              {t("common.dismiss")}
            </Button>
          </AlertDescription>
        </Alert>
      )}
      {conflicts.length > 0 && (
        <Alert variant="destructive">
          <AlertDescription className="space-y-2">
            <p>{t("conflict.waiting")}</p>
            <Button variant="outline" size="sm" onClick={() => setLater([])}>
              {t("conflict.compare")}
            </Button>
          </AlertDescription>
        </Alert>
      )}
      <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_17rem]">
        <BlocksFormContext value={blocksForm}>
          {/* A change of focus saves. The margin keeps a focused field below the save state. */}
          <div className="min-w-0 space-y-6 **:scroll-mt-16" onBlur={() => store.leaveField()}>
            <SaveBar state={state} onRetry={() => void store.flush()} onShowError={firstError} />
            {fields.some((field) => field.required) && (
              <p className="text-sm text-muted-foreground">{t("entry.requiredNote")}</p>
            )}
            {fields.length === 0 && (
              <p className="text-sm text-muted-foreground">{t("entry.noFields")}</p>
            )}
            {translated.length > 0 && Object.keys(values.locales).length === 0 && (
              // A deleted or hidden language can leave a draft without any.
              <Alert>
                <AlertTitle>{t("entry.noTranslationTitle")}</AlertTitle>
                <AlertDescription>{t("entry.noTranslationText")}</AlertDescription>
              </Alert>
            )}
            {translated.length > 0 && (
              <Tabs value={tab} onValueChange={(value) => setChosen(String(value))}>
                <TabsList aria-label={t("entry.languages")}>
                  {locales.map((locale) => (
                    <TabsTrigger key={locale.code} value={locale.code}>
                      <span className="wrap-anywhere">
                        {locale.code === defaultLocale
                          ? t("entry.defaultLanguage", { name: locale.name })
                          : locale.name}
                      </span>
                      <span className="text-xs text-muted-foreground">
                        {t(`entry.state.${localeState(entry, values, locale.code)}`)}
                      </span>
                      {translated.some((field) => hasErrors(locale.code, field.id)) && (
                        <span className="text-xs text-destructive">
                          {t("entry.fieldsWithErrors")}
                        </span>
                      )}
                    </TabsTrigger>
                  ))}
                </TabsList>
                {locales.map((locale) => (
                  <TabsContent key={locale.code} value={locale.code} className="pt-4">
                    {panel(locale.code)}
                  </TabsContent>
                ))}
              </Tabs>
            )}
            {shared.length > 0 &&
              (translated.length > 0 ? (
                <fieldset className="min-w-0 rounded-xl border p-4">
                  <legend className="px-1 font-medium">{t("entry.shared")}</legend>
                  {/* The space between fields must not start at the legend. */}
                  <div className="space-y-5">
                    <p className="text-sm text-muted-foreground">{t("entry.sharedText")}</p>
                    {shared.map((field) => control(field, ""))}
                  </div>
                </fieldset>
              ) : (
                <div className="space-y-5">{shared.map((field) => control(field, ""))}</div>
              ))}
          </div>
        </BlocksFormContext>
        <aside className="min-w-0 lg:self-start">
          <StatusPanel
            store={store}
            state={state}
            types={types}
            locale={translated.length > 0 ? tab : defaultLocale}
            localeName={localeName}
            onProblem={showErrors}
            onDeleted={() => void deleted()}
          />
        </aside>
      </div>
      {conflicts.some((conflict) => !later.includes(choiceKey(conflict))) && (
        <ConflictDialog
          conflicts={conflicts}
          fields={fields}
          types={blockTypes ?? []}
          related={state.related}
          assets={state.assets}
          localeName={localeName}
          onResolve={(theirs) => void store.resolve(theirs)}
          onClose={() => setLater(conflicts.map(choiceKey))}
        />
      )}
      {removing && (
        <ConfirmDialog
          title={t("entry.removeTranslationTitle", { language: localeName(removing.code) })}
          description={t("entry.removeTranslationText")}
          confirmLabel={t("entry.removeConfirm")}
          onConfirm={async () => store.removeLocale(removing.code)}
          onClose={() => setRemoving(undefined)}
          returnFocus={returnFocusTo(removing.button)}
        />
      )}
      {asking && (
        <AlertDialog open onOpenChange={(open) => !open && blocker.reset?.()}>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>
                {t(asking === "uploads" ? "entry.leaveUploadsTitle" : "entry.leaveTitle")}
              </AlertDialogTitle>
              <AlertDialogDescription>
                {t(
                  asking === "saving"
                    ? "entry.leaveSaving"
                    : asking === "uploads"
                      ? "entry.leaveUploadsText"
                      : "entry.leaveText",
                )}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>{t("entry.stay")}</AlertDialogCancel>
              <Button variant="destructive" onClick={() => void leave()}>
                {t(asking === "uploads" ? "entry.leaveUploads" : "entry.leave")}
              </Button>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      )}
    </div>
  );
}
