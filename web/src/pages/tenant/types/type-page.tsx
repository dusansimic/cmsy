import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useId, useReducer, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Link,
  useBeforeUnload,
  useBlocker,
  useNavigate,
  useParams,
  useSearchParams,
} from "react-router";
import { errorDetail } from "@/api/errors";
import { useScope } from "@/api/scope-context";
import { useErrorText } from "@/api/use-error-text";
import { BusyIcon } from "@/components/busy-icon";
import { returnFocusTo } from "@/components/dialogs";
import { PageHeading } from "@/components/page-heading";
import { LoadError, Loading } from "@/components/query-state";
import { Alert, AlertDescription } from "@/components/ui/alert";
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button, buttonVariants } from "@/components/ui/button";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import {
  type ChangePlan,
  type ContentType,
  ContentTypeKind,
  type ListContentTypesResponse,
  SchemaService,
  type TypeChange,
} from "@/gen/cmsy/v1/schema_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { homePath, loginPath } from "@/lib/paths";
import { useNoticeStore } from "@/stores/notices";
import { useMe } from "../../shared/me";
import { DeleteTypeDialog } from "./delete-type-dialog";
import { FieldList } from "./field-list";
import { ReviewDialog } from "./review-dialog";
import { SchemaChanged } from "./schema-changed";
import { type SettingsErrors, TypeSettings } from "./type-settings";
import {
  apiNamePattern,
  editorReducer,
  hasEdits,
  openEditor,
  previewUrlPattern,
  reservedTypeNames,
  toChange,
  type TypeAction,
} from "./type-state";

/** Asks before the user leaves the page with edits. */
function useLeaveGuard(dirty: boolean) {
  const scope = useScope();
  const navigate = useNavigate();
  // Set for a navigation that must not ask, such as after a save.
  const leavingRef = useRef(false);
  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) =>
      dirty &&
      !leavingRef.current &&
      currentLocation.pathname !== nextLocation.pathname &&
      // The session ended, so the edits cannot be saved.
      nextLocation.pathname !== loginPath(scope),
  );
  useBeforeUnload((event) => {
    if (dirty) {
      event.preventDefault();
    }
  });
  const goTo = async (path: string) => {
    leavingRef.current = true;
    await navigate(path, { replace: true });
    leavingRef.current = false;
  };
  return { blocker, goTo };
}

interface EditorProps {
  initial: ContentType | undefined;
  /** The kind of a new type. */
  newKind: ContentTypeKind | undefined;
  list: ListContentTypesResponse;
  refetch: () => Promise<{ data?: ListContentTypesResponse; error: unknown }>;
}

function TypeEditor({ initial, newKind, list, refetch }: EditorProps) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const queryClient = useQueryClient();
  const show = useNoticeStore((state) => state.show);
  const { user } = useMe();
  const isAdmin = user?.role === Role.ADMIN;
  const base = `${homePath(useScope())}/types`;
  const deleteId = useId();
  const page = useRef<HTMLDivElement>(null);
  const [editor, dispatch] = useReducer(editorReducer, undefined, () =>
    openEditor(initial, newKind),
  );
  const { saved, edit } = editor;
  const dirty = hasEdits(edit, saved);
  const { blocker, goTo } = useLeaveGuard(dirty);
  const planChange = useMutation(SchemaService.method.planChange);
  const [attempted, setAttempted] = useState(false);
  const [failure, setFailure] = useState<unknown>();
  const [review, setReview] = useState<{
    change: TypeChange;
    plan: ChangePlan;
    button: HTMLElement;
  }>();
  const [deleting, setDeleting] = useState<HTMLElement>();

  const settingsErrors = (): SettingsErrors => {
    const errors: SettingsErrors = {};
    if (!edit.label.trim()) {
      errors.label = t("validation.required");
    } else if (edit.label.length > 100) {
      errors.label = t("validation.tooLong", { max: 100 });
    }
    if (!apiNamePattern.test(edit.name)) {
      errors.name = t("validation.apiName");
    } else if (reservedTypeNames.has(edit.name)) {
      errors.name = t("errors.reason.NAME_RESERVED", { subject: edit.name });
    } else if (list.types.some((type) => type.id !== edit.id && type.name === edit.name)) {
      errors.name = t("errors.reason.NAME_TAKEN", { subject: edit.name });
    }
    if (edit.previewUrl.length > 500 || !previewUrlPattern.test(edit.previewUrl)) {
      errors.previewUrl = t("validation.previewUrl");
    }
    return errors;
  };

  const change = (action: TypeAction) => {
    setFailure(undefined);
    dispatch(action);
  };

  const startReview = async (button: HTMLElement) => {
    setAttempted(true);
    setFailure(undefined);
    if (Object.keys(settingsErrors()).length > 0) {
      requestAnimationFrame(() =>
        page.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus(),
      );
      return;
    }
    const requested = toChange(edit);
    try {
      const { plan } = await planChange.mutateAsync({ change: requested });
      if (plan) {
        setReview({ change: requested, plan, button });
      }
    } catch (error) {
      setFailure(error);
    }
  };

  const applied = async (type: ContentType | undefined) => {
    // Before the new list arrives, which has the name of a new type.
    setAttempted(false);
    await queryClient.invalidateQueries();
    setReview(undefined);
    const done = saved
      ? edit.kind === ContentTypeKind.BLOCK
        ? "types.blockSaved"
        : "types.saved"
      : edit.kind === ContentTypeKind.BLOCK
        ? "types.blockCreated"
        : "types.created";
    show(t(done, { label: type?.label ?? edit.label }));
    if (type && saved?.name === type.name) {
      dispatch({ type: "load", saved: type });
    } else if (type) {
      await goTo(`${base}/${type.name}`);
    }
  };

  const reload = async () => {
    const { data, error } = await refetch();
    // Without the new version, the edits stay.
    if (error || !data) {
      show(errorText(error));
      return;
    }
    const fresh = data.types.find((type) => type.id === saved?.id);
    setReview(undefined);
    setFailure(undefined);
    setAttempted(false);
    if (!fresh) {
      show(t("types.gone"));
      await goTo(base);
      return;
    }
    dispatch({ type: "load", saved: fresh });
    document.getElementById("main")?.focus();
    if (fresh.name !== saved?.name) {
      await goTo(`${base}/${fresh.name}`);
    }
  };

  const deleted = async () => {
    await goTo(base);
    await queryClient.invalidateQueries();
    show(t(isBlock ? "types.blockDeleted" : "types.deleted", { label: saved?.label ?? "" }));
  };

  const changed = errorDetail(failure)?.reason === ErrorReason.SCHEMA_CHANGED;
  const isBlock = edit.kind === ContentTypeKind.BLOCK;

  return (
    <div ref={page} className="space-y-8">
      <div className="space-y-6">
        <Link to={base} className="inline-block rounded-sm text-sm underline underline-offset-4">
          {t("types.back")}
        </Link>
        <PageHeading
          title={saved?.label ?? t(isBlock ? "types.newBlockTitle" : "types.newTitle")}
        />
      </div>
      <TypeSettings
        editor={editor}
        dispatch={change}
        errors={attempted ? settingsErrors() : {}}
        isAdmin={isAdmin}
      />
      <FieldList
        editor={editor}
        dispatch={change}
        types={list.types}
        maxFields={list.maxFields}
        isAdmin={isAdmin}
      />
      <div className="space-y-3 border-t pt-6">
        {changed && saved ? (
          <SchemaChanged onReload={reload} />
        ) : (
          failure !== undefined && (
            <Alert variant="destructive">
              <AlertDescription>{errorText(failure)}</AlertDescription>
            </Alert>
          )
        )}
        <div className="flex flex-wrap items-center gap-3">
          <Button
            disabled={planChange.isPending}
            focusableWhenDisabled
            onClick={(event) => void startReview(event.currentTarget)}
          >
            {planChange.isPending && <BusyIcon />}
            {t("review.button")}
          </Button>
          {dirty && <p className="text-sm text-muted-foreground">{t("types.unsaved")}</p>}
        </div>
      </div>
      {isAdmin && saved?.hidden && (
        <section aria-labelledby={deleteId} className="space-y-3 border-t pt-6">
          <h2 id={deleteId} className="text-lg font-medium">
            {t(isBlock ? "types.deleteBlockSection" : "types.deleteSection")}
          </h2>
          <p className="text-sm text-muted-foreground">
            {t(isBlock ? "types.deleteBlockLead" : "types.deleteLead")}
          </p>
          <Button variant="destructive" onClick={(event) => setDeleting(event.currentTarget)}>
            {t("types.delete")}
          </Button>
          {deleting && (
            <DeleteTypeDialog
              type={saved}
              onDeleted={deleted}
              onClose={() => setDeleting(undefined)}
              returnFocus={returnFocusTo(deleting)}
            />
          )}
        </section>
      )}
      {review && (
        <ReviewDialog
          change={review.change}
          plan={review.plan}
          isAdmin={isAdmin}
          onApplied={applied}
          onReload={saved ? reload : undefined}
          onClose={() => setReview(undefined)}
          returnFocus={returnFocusTo(review.button)}
        />
      )}
      {blocker.state === "blocked" && (
        <AlertDialog open onOpenChange={(open) => !open && blocker.reset()}>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>{t("types.leaveTitle")}</AlertDialogTitle>
              <AlertDialogDescription>{t("types.leaveText")}</AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>{t("types.stay")}</AlertDialogCancel>
              <Button variant="destructive" onClick={() => blocker.proceed()}>
                {t("types.leave")}
              </Button>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      )}
    </div>
  );
}

/** Loads the type, and keeps it while the user edits it. */
function TypeLoader({
  name,
  newKind,
}: {
  name: string | undefined;
  newKind: ContentTypeKind | undefined;
}) {
  const { t } = useTranslation();
  const base = `${homePath(useScope())}/types`;
  const list = useQuery(SchemaService.method.listContentTypes);
  const [loaded, setLoaded] = useState<{ type: ContentType | undefined }>();

  // Old data of the cache has an old revision, so wait for the new request.
  if (!loaded && list.data && list.isFetchedAfterMount) {
    const type = list.data.types.find((item) => item.name === name);
    if (name === undefined || type) {
      setLoaded({ type });
    }
  }

  if (loaded && list.data) {
    return (
      <TypeEditor initial={loaded.type} newKind={newKind} list={list.data} refetch={list.refetch} />
    );
  }
  if (list.isError && !list.isFetching) {
    return <LoadError error={list.error} onRetry={list.refetch} />;
  }
  if (list.isFetching || !list.data) {
    return <Loading />;
  }
  return (
    <div className="space-y-6">
      <PageHeading title={t("types.unknownTitle")}>{t("types.unknownText")}</PageHeading>
      <Link to={base} className={buttonVariants()}>
        {t("types.back")}
      </Link>
    </div>
  );
}

export function TypePage() {
  const { type } = useParams();
  const [params] = useSearchParams();
  // Only for a new type: the address of a saved type has its name.
  const newKind = !type && params.get("kind") === "block" ? ContentTypeKind.BLOCK : undefined;
  // The key gives each type its own edits.
  const key = type ?? (newKind ? "?block" : "");
  return <TypeLoader key={key} name={type} newKind={newKind} />;
}
