/** The details of one asset. */
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { Code, ConnectError } from "@connectrpc/connect";
import { useQueryClient } from "@tanstack/react-query";
import { Download, ExternalLink } from "lucide-react";
import { type FormEvent, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useBeforeUnload, useBlocker, useNavigate, useParams } from "react-router";
import { errorDetail, violationField } from "@/api/errors";
import { useScope } from "@/api/scope-context";
import { useErrorText } from "@/api/use-error-text";
import { BusyIcon } from "@/components/busy-icon";
import { CopyField } from "@/components/copy-field";
import { ConfirmDialog, returnFocusTo } from "@/components/dialogs";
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
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { AssetService } from "@/gen/cmsy/v1/assets_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { type Locale, LocaleService } from "@/gen/cmsy/v1/locales_pb";
import { type Asset, AssetKind } from "@/gen/cmsy/v1/media_pb";
import { ContentTypeKind, SchemaService } from "@/gen/cmsy/v1/schema_pb";
import { formatDateTime, formatSize, toDate } from "@/lib/format";
import { homePath, loginPath } from "@/lib/paths";
import { useNoticeStore } from "@/stores/notices";
import { useEntryTitle } from "../entries/entry-status";
import { acceptAttribute, altText, kindKey } from "./asset-kinds";
import { FocusPointInput, type Point } from "./focus-point";
import { UploadList } from "./upload-list";
import { FileButton } from "./upload-zone";
import { useLibraryChanged, useUploads } from "./use-uploads";

/** The values that the user changed. All others come from the server. */
interface Edits {
  fileName?: string;
  focus?: Point;
  alts: Record<string, string>;
}

const noEdits: Edits = { alts: {} };

const badName = /[\p{Cc}/\\]/u;

/** The player or the link of a file that is not a picture. */
function Preview({ asset }: { asset: Asset }) {
  const { t } = useTranslation();

  if (asset.kind === AssetKind.VIDEO) {
    return (
      // oxlint-disable-next-line jsx-a11y/media-has-caption -- The library has no captions for a file.
      <video
        controls
        preload="metadata"
        src={asset.url}
        aria-label={asset.fileName}
        className="max-h-[60vh] w-full rounded-lg bg-muted"
      />
    );
  }
  if (asset.kind === AssetKind.AUDIO) {
    return (
      // oxlint-disable-next-line jsx-a11y/media-has-caption -- The library has no captions for a file.
      <audio
        controls
        preload="metadata"
        src={asset.url}
        aria-label={asset.fileName}
        className="w-full"
      />
    );
  }
  return (
    <a
      href={asset.url}
      target="_blank"
      rel="noreferrer"
      className={buttonVariants({ variant: "outline" })}
    >
      <ExternalLink aria-hidden="true" />
      {t("media.openFile")}
    </a>
  );
}

/** The name, the focus point and the alternative texts. */
function AssetForm({
  asset,
  locales,
  leaving,
}: {
  asset: Asset;
  locales: Locale[];
  leaving: { current: boolean };
}) {
  const { t } = useTranslation();
  const scope = useScope();
  const errorText = useErrorText();
  const queryClient = useQueryClient();
  const show = useNoticeStore((state) => state.show);
  const update = useMutation(AssetService.method.updateAsset);
  const [edits, setEdits] = useState<Edits>(noEdits);
  const [failure, setFailure] = useState<unknown>();
  const [checked, setChecked] = useState(false);
  const [busy, setBusy] = useState(false);
  const nameId = useId();
  const altId = useId();
  const readOnly = !asset.canChange;
  const image = asset.kind === AssetKind.IMAGE;

  const fileName = edits.fileName ?? asset.fileName;
  const saved: Point = { x: asset.focus?.x ?? 0.5, y: asset.focus?.y ?? 0.5 };
  const focus = edits.focus ?? saved;
  const changes = {
    fileName: fileName === asset.fileName ? undefined : fileName,
    focus: focus.x === saved.x && focus.y === saved.y ? undefined : focus,
    altTexts: Object.entries(edits.alts)
      .filter(([locale, text]) => text !== altText(asset, locale))
      .map(([locale, text]) => ({ locale, text })),
  };
  const dirty =
    !readOnly &&
    (changes.fileName !== undefined || changes.focus !== undefined || changes.altTexts.length > 0);

  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) =>
      dirty &&
      !leaving.current &&
      currentLocation.pathname !== nextLocation.pathname &&
      // The session ended, so the edits cannot be saved.
      nextLocation.pathname !== loginPath(scope),
  );
  useBeforeUnload((event) => {
    if (dirty) {
      event.preventDefault();
    }
  });

  const nameProblem =
    fileName === "" ? t("validation.required") : badName.test(fileName) ? t("media.badName") : "";
  const nameError =
    (checked && nameProblem) || (violationField(failure) === "fileName" ? errorText(failure) : "");

  const save = async (event: FormEvent) => {
    event.preventDefault();
    setChecked(true);
    if (busy || !dirty) {
      return;
    }
    if (changes.fileName !== undefined && nameProblem) {
      document.getElementById(nameId)?.focus();
      return;
    }
    setBusy(true);
    setFailure(undefined);
    const sent = edits;
    try {
      await update.mutateAsync({ id: asset.id, revision: asset.revision, ...changes });
      await queryClient.invalidateQueries();
      // The server can change a name, so the sent values are not edits any more.
      setEdits((now) => ({
        ...(now.fileName !== sent.fileName && { fileName: now.fileName }),
        ...(now.focus !== sent.focus && { focus: now.focus }),
        alts: Object.fromEntries(
          Object.entries(now.alts).filter(([locale, text]) => sent.alts[locale] !== text),
        ),
      }));
      setChecked(false);
      show(t("common.saved"));
    } catch (error) {
      // Also for a change of the rights. The edits stay on top of the new data.
      if (errorDetail(error) !== undefined) {
        await queryClient.invalidateQueries();
      }
      setFailure(error);
    }
    setBusy(false);
  };

  const conflict = errorDetail(failure)?.reason === ErrorReason.ASSET_CHANGED;

  return (
    <form noValidate className="space-y-5" onSubmit={(event) => void save(event)}>
      {image ? (
        <FocusPointInput
          asset={asset}
          alt={altText(asset, locales[0]?.code ?? "") || asset.fileName}
          point={focus}
          disabled={readOnly}
          onChange={(point) => setEdits({ ...edits, focus: point })}
        />
      ) : (
        <Preview asset={asset} />
      )}
      <Field data-invalid={nameError ? true : undefined}>
        <FieldLabel htmlFor={nameId}>{t("media.fileName")}</FieldLabel>
        <Input
          id={nameId}
          autoComplete="off"
          maxLength={200}
          readOnly={readOnly}
          aria-invalid={nameError ? true : undefined}
          aria-describedby={nameError ? `${nameId}-error` : undefined}
          value={fileName}
          onChange={(event) => {
            setFailure(undefined);
            setEdits({ ...edits, fileName: event.target.value });
          }}
        />
        {nameError && <FieldError id={`${nameId}-error`}>{nameError}</FieldError>}
      </Field>
      {image && (
        <fieldset className="min-w-0 space-y-3">
          <legend className="mb-2 text-sm font-medium">{t("media.altTitle")}</legend>
          <p className="text-sm text-muted-foreground">{t("media.altHelp")}</p>
          {locales.map(({ code, name }) => (
            <Field key={code}>
              <FieldLabel htmlFor={`${altId}-${code}`}>
                {t("media.altLabel", { language: name })}
              </FieldLabel>
              <Input
                id={`${altId}-${code}`}
                lang={code}
                autoComplete="off"
                maxLength={500}
                readOnly={readOnly}
                value={edits.alts[code] ?? altText(asset, code)}
                onChange={(event) =>
                  setEdits({ ...edits, alts: { ...edits.alts, [code]: event.target.value } })
                }
              />
            </Field>
          ))}
        </fieldset>
      )}
      {failure !== undefined && violationField(failure) !== "fileName" && (
        <Alert variant="destructive">
          <AlertDescription>
            {errorText(failure)} {conflict && t("media.changedText")}
          </AlertDescription>
        </Alert>
      )}
      {!readOnly && (
        <div className="flex flex-wrap items-center gap-3">
          <Button
            type="submit"
            disabled={!dirty || busy}
            focusableWhenDisabled
            className="aria-disabled:opacity-50"
          >
            {busy && <BusyIcon />}
            {t("common.save")}
          </Button>
          {dirty && <p className="text-sm text-muted-foreground">{t("entry.edited")}</p>}
        </div>
      )}
      {blocker.state === "blocked" && (
        <AlertDialog open onOpenChange={(open) => !open && blocker.reset()}>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>{t("types.leaveTitle")}</AlertDialogTitle>
              <AlertDialogDescription>{t("media.leaveText")}</AlertDialogDescription>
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
    </form>
  );
}

function Uses({ asset }: { asset: Asset }) {
  const { t } = useTranslation();
  const home = homePath(useScope());
  const entryTitle = useEntryTitle();
  const heading = useId();
  const uses = useQuery(AssetService.method.listAssetUses, { id: asset.id });
  const types = useQuery(SchemaService.method.listContentTypes);

  const content = () => {
    if (!uses.data || !types.data) {
      const failed = uses.isError ? uses : types.isError ? types : undefined;
      return failed ? <LoadError error={failed.error} onRetry={failed.refetch} /> : <Loading />;
    }
    if (uses.data.uses.length === 0) {
      return <p className="text-sm text-muted-foreground">{t("media.notUsed")}</p>;
    }
    const more = Number(uses.data.total) - uses.data.uses.length;
    return (
      <>
        <ul className="divide-y rounded-lg border text-sm">
          {uses.data.uses.map((use) => {
            const entry = use.entry!;
            const type = types.data.types.find((item) => item.id === entry.typeId);
            // A single type has its form at the address of the type.
            const path =
              type &&
              `${home}/content/${type.name}${type.kind === ContentTypeKind.SINGLE ? "" : `/${entry.id}`}`;
            return (
              <li key={`${entry.id}/${use.fieldLabel}`} className="p-2 wrap-anywhere">
                {path ? (
                  <Link to={path} className="font-medium underline underline-offset-4">
                    {entryTitle(entry)}
                  </Link>
                ) : (
                  <span className="font-medium">{entryTitle(entry)}</span>
                )}
                <span className="block text-muted-foreground">
                  {[
                    type?.label,
                    t("entry.usedField", { field: use.fieldLabel }),
                    use.inDraft && t("entry.usedDraft"),
                    use.inPublished && t("entry.usedPublished"),
                  ]
                    .filter(Boolean)
                    .join(", ")}
                </span>
              </li>
            );
          })}
        </ul>
        {more > 0 && (
          <p className="text-sm text-muted-foreground">{t("media.moreUses", { count: more })}</p>
        )}
      </>
    );
  };

  return (
    <section aria-labelledby={heading} className="space-y-3">
      <h2 id={heading} className="text-lg font-medium">
        {t("media.usedIn")}
      </h2>
      {content()}
    </section>
  );
}

function Row({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="wrap-anywhere">{value}</dd>
    </div>
  );
}

/** The data of the file, its address, and the actions on the file. */
function AssetPanel({ asset, onDelete }: { asset: Asset; onDelete: () => Promise<unknown> }) {
  const { t } = useTranslation();
  const { store } = useUploads();
  const reasonId = useId();
  const [replacing, setReplacing] = useState<{ file: File; button: HTMLElement | null }>();
  const [deleting, setDeleting] = useState<HTMLElement>();
  const created = toDate(asset.createdAt);

  return (
    <div className="space-y-4 rounded-xl border p-4 text-sm">
      <dl className="space-y-2">
        <Row label={t("media.data.kind")} value={t(`media.kind.${kindKey(asset.kind)}`)} />
        <Row label={t("media.data.type")} value={asset.mimeType} />
        <Row label={t("media.data.size")} value={formatSize(Number(asset.size))} />
        {asset.width > 0 && (
          <Row label={t("media.data.pixels")} value={`${asset.width} × ${asset.height}`} />
        )}
        {created && (
          <Row
            label={t("media.data.uploaded")}
            value={t("entry.by", { time: formatDateTime(created), name: asset.createdByName })}
          />
        )}
        <Row label={t("media.data.version")} value={String(asset.version)} />
      </dl>
      <CopyField
        label={t("media.address")}
        value={new URL(asset.url, window.location.origin).href}
        help={asset.resizable ? t("media.addressResize") : undefined}
      />
      <a
        href={asset.url}
        download={asset.fileName}
        className={buttonVariants({ variant: "outline", className: "w-full" })}
      >
        <Download aria-hidden="true" />
        {t("media.download")}
      </a>
      {asset.canChange && (
        <div className="space-y-4 border-t pt-4">
          <div className="space-y-2">
            <FileButton
              label={t("media.replace")}
              multiple={false}
              accept={acceptAttribute([asset.kind])}
              variant="outline"
              onFiles={([file]) =>
                setReplacing({
                  file: file!,
                  button:
                    document.activeElement instanceof HTMLElement ? document.activeElement : null,
                })
              }
            />
            <p className="text-muted-foreground">{t("media.replaceHelp")}</p>
          </div>
          <div className="space-y-2">
            <Button
              variant="destructive"
              disabled={asset.inUse}
              focusableWhenDisabled
              className="aria-disabled:opacity-50"
              aria-describedby={asset.inUse ? reasonId : undefined}
              onClick={(event) => setDeleting(event.currentTarget)}
            >
              {t("media.delete")}
            </Button>
            {asset.inUse && (
              <p id={reasonId} className="text-muted-foreground">
                {t("media.deleteUsed")}
              </p>
            )}
          </div>
        </div>
      )}
      {replacing && (
        <ConfirmDialog
          title={t("media.replaceTitle", { name: asset.fileName })}
          description={t("media.replaceText", { name: replacing.file.name })}
          confirmLabel={t("media.replace")}
          destructive={false}
          onConfirm={async () => store.add([replacing.file], asset.id)}
          onClose={() => setReplacing(undefined)}
          returnFocus={returnFocusTo(replacing.button)}
        />
      )}
      {deleting && (
        <ConfirmDialog
          title={t("media.deleteTitle", { name: asset.fileName })}
          description={t("media.deleteText")}
          confirmLabel={t("media.delete")}
          onConfirm={onDelete}
          onClose={() => setDeleting(undefined)}
          returnFocus={returnFocusTo(deleting)}
        />
      )}
    </div>
  );
}

function Details({ id }: { id: string }) {
  const { t } = useTranslation();
  const home = homePath(useScope());
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const show = useNoticeStore((state) => state.show);
  const query = useQuery(AssetService.method.getAsset, { id });
  const locales = useQuery(LocaleService.method.listLocales);
  const remove = useMutation(AssetService.method.deleteAsset);
  // Set for a navigation that must not ask, after the deletion.
  const leaving = useRef(false);

  // A new version of the file arrived.
  useLibraryChanged(() => queryClient.invalidateQueries());

  const back = (
    <Link
      to={`${home}/media`}
      className="inline-block rounded-sm text-sm underline underline-offset-4"
    >
      {t("media.back")}
    </Link>
  );
  const code = query.isError ? ConnectError.from(query.error).code : undefined;

  if (code === Code.NotFound || code === Code.InvalidArgument) {
    return (
      <div className="space-y-6">
        {back}
        <PageHeading title={t("media.unknownTitle")}>{t("media.unknownText")}</PageHeading>
      </div>
    );
  }
  const asset = query.data?.asset;
  if (!asset || !locales.data) {
    const failed = query.isError ? query : locales.isError ? locales : undefined;
    return failed ? <LoadError error={failed.error} onRetry={failed.refetch} /> : <Loading />;
  }

  const onDelete = async () => {
    try {
      await remove.mutateAsync({ id });
    } catch (error) {
      // For example, an entry uses the file now.
      void queryClient.invalidateQueries();
      throw error;
    }
    leaving.current = true;
    await navigate(`${home}/media`, { replace: true });
    void queryClient.invalidateQueries();
    show(t("media.deleted"));
  };

  return (
    <div className="space-y-6">
      <div className="space-y-3">
        {back}
        <PageHeading title={asset.fileName}>{t("media.publicNote")}</PageHeading>
      </div>
      {!asset.canChange && (
        <Alert>
          <AlertDescription>
            {t(asset.mine ? "media.readOnlyUsed" : "media.readOnlyOther")}
          </AlertDescription>
        </Alert>
      )}
      <UploadList show={(upload) => upload.assetId === asset.id} />
      <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_18rem]">
        <div className="min-w-0 space-y-8">
          <AssetForm
            asset={asset}
            locales={locales.data.locales.filter((locale) => !locale.hidden)}
            leaving={leaving}
          />
          <Uses asset={asset} />
        </div>
        <aside className="min-w-0 lg:self-start">
          <AssetPanel asset={asset} onDelete={onDelete} />
        </aside>
      </div>
    </div>
  );
}

export function AssetPage() {
  const { asset = "" } = useParams();
  return <Details key={asset} id={asset} />;
}
