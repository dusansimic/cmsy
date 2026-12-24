/** The API address and the tokens of the tenant of the scope. */
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { useQueryClient } from "@tanstack/react-query";
import { addDays, addYears, endOfDay, format, parseISO, startOfDay } from "date-fns";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Choice } from "@/components/choice";
import { CopyField } from "@/components/copy-field";
import { DataTable } from "@/components/data-table";
import {
  ConfirmDialog,
  DialogButtons,
  ModalDialog,
  type ReturnFocus,
  returnFocusTo,
} from "@/components/dialogs";
import { useAppForm, useServerError, useValidators, validationLogic } from "@/components/form";
import { EmptyState, LoadError, Loading } from "@/components/query-state";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { type ApiToken, ApiTokenKind, ApiTokenService } from "@/gen/cmsy/v1/api_tokens_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { formatAgo, formatDateTime, toDate } from "@/lib/format";
import { useNoticeStore } from "@/stores/notices";
import { SecretDialog } from "./secret-dialog";

const kinds: Partial<Record<number, "published" | "preview">> = {
  [ApiTokenKind.PUBLISHED]: "published",
  [ApiTokenKind.PREVIEW]: "preview",
};

/** The end of a token for each choice. "date" is the choice with an own day. */
function endOf(choice: string, date: string): Date | undefined {
  switch (choice) {
    case "30":
    case "90":
      return addDays(new Date(), Number(choice));
    case "year":
      return addYears(new Date(), 1);
    case "date":
      return endOfDay(parseISO(date));
    default:
      return undefined;
  }
}

interface NewToken {
  name: string;
  kind: ApiTokenKind;
  end: string;
  date: string;
}

const emptyToken: NewToken = { name: "", kind: ApiTokenKind.PUBLISHED, end: "none", date: "" };

interface CreateProps {
  apiUrl: string;
  onClose: () => void;
  returnFocus: ReturnFocus;
}

function CreateDialog({ apiUrl, onClose, returnFocus }: CreateProps) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const validators = useValidators();
  const server = useServerError();
  // The token is a secret. It is only in the state of this dialog.
  const create = useMutation(ApiTokenService.method.createApiToken);

  const form = useAppForm({
    defaultValues: emptyToken,
    validationLogic,
    onSubmit: async ({ value }) => {
      const end = endOf(value.end, value.date);
      await server.run(
        async () => {
          await create.mutateAsync({
            name: value.name.trim(),
            kind: value.kind,
            expiresAt: end && timestampFromDate(end),
          });
          await queryClient.invalidateQueries();
        },
        {},
        { [ErrorReason.LIMIT_REACHED]: t("apiTokens.limit") },
      );
    },
  });

  if (create.data) {
    const { apiToken, secret } = create.data;
    return (
      <SecretDialog
        title={t("apiTokens.secretTitle", { name: apiToken?.name ?? "" })}
        description={t("apiTokens.secretOnce")}
        label={t("apiTokens.secretLabel")}
        secret={secret}
        example={{
          label: t("apiTokens.example"),
          value: `curl -H "Authorization: Bearer ${secret}" ${apiUrl}/schema`,
        }}
        warning={
          apiToken?.kind === ApiTokenKind.PREVIEW ? t("apiTokens.previewWarning") : undefined
        }
        onClose={onClose}
        returnFocus={returnFocus}
      />
    );
  }
  return (
    <ModalDialog title={t("apiTokens.createTitle")} onClose={onClose} returnFocus={returnFocus}>
      <form.AppForm>
        <form.Form server={server}>
          <form.FormError />
          <form.AppField name="name" validators={{ onDynamic: validators.text(100) }}>
            {(field) => (
              <field.TextField
                label={t("apiTokens.name")}
                help={t("apiTokens.nameHelp")}
                autoComplete="off"
                required
              />
            )}
          </form.AppField>
          <form.AppField name="kind">
            {(field) => (
              <fieldset className="space-y-2">
                <legend className="mb-2 text-sm font-medium">{t("apiTokens.kind")}</legend>
                {[ApiTokenKind.PUBLISHED, ApiTokenKind.PREVIEW].map((kind) => (
                  <Choice
                    key={kind}
                    type="radio"
                    name={field.name}
                    checked={field.state.value === kind}
                    onChange={() => field.handleChange(kind)}
                    label={t(`apiTokens.${kinds[kind] ?? "unknownKind"}`)}
                    help={t(
                      kind === ApiTokenKind.PREVIEW
                        ? "apiTokens.previewHelp"
                        : "apiTokens.publishedHelp",
                    )}
                  />
                ))}
              </fieldset>
            )}
          </form.AppField>
          <form.AppField name="end">
            {(field) => (
              <field.SelectField
                label={t("apiTokens.end")}
                help={t("apiTokens.endHelp")}
                options={[
                  { value: "none", label: t("apiTokens.endNone") },
                  { value: "30", label: t("apiTokens.end30") },
                  { value: "90", label: t("apiTokens.end90") },
                  { value: "year", label: t("apiTokens.endYear") },
                  { value: "date", label: t("apiTokens.endDate") },
                ]}
              />
            )}
          </form.AppField>
          <form.Subscribe selector={(state) => state.values.end}>
            {(end) =>
              end === "date" && (
                <form.AppField
                  name="date"
                  validators={{
                    onDynamic: ({ value }) => {
                      if (!value) {
                        return t("validation.required");
                      }
                      return parseISO(value) < startOfDay(new Date())
                        ? t("apiTokens.datePast")
                        : undefined;
                    },
                  }}
                >
                  {(field) => (
                    <field.TextField
                      label={t("apiTokens.date")}
                      help={t("apiTokens.dateHelp")}
                      type="date"
                      min={format(new Date(), "yyyy-MM-dd")}
                      required
                    />
                  )}
                </form.AppField>
              )
            }
          </form.Subscribe>
          <DialogButtons onCancel={onClose}>
            <form.SubmitButton>{t("apiTokens.submit")}</form.SubmitButton>
          </DialogButtons>
        </form.Form>
      </form.AppForm>
    </ModalDialog>
  );
}

function Address({ apiUrl }: { apiUrl: string }) {
  const { t } = useTranslation();
  const id = useId();
  const link = "rounded-sm underline underline-offset-4";

  return (
    <div className="max-w-2xl space-y-3">
      <CopyField label={t("apiTokens.address")} value={apiUrl} />
      <div className="space-y-1 text-sm">
        <p>
          <span id={id}>{t("apiTokens.documents")}:</span>{" "}
          <a className={link} href={`${apiUrl}/schema`} aria-describedby={`${id}-help`}>
            {t("apiTokens.schema")}
          </a>
          {", "}
          <a className={link} href={`${apiUrl}/openapi.json`} aria-describedby={`${id}-help`}>
            {t("apiTokens.openapi")}
          </a>
        </p>
        <p id={`${id}-help`} className="text-muted-foreground">
          {t("apiTokens.documentsHelp")}
        </p>
      </div>
    </div>
  );
}

function Tokens({
  tokens,
  onDelete,
}: {
  tokens: ApiToken[];
  onDelete: (token: ApiToken, button: HTMLElement) => void;
}) {
  const { t } = useTranslation();

  if (tokens.length === 0) {
    return <EmptyState title={t("apiTokens.emptyTitle")} text={t("apiTokens.emptyText")} />;
  }
  return (
    <DataTable
      label={t("apiTokens.title")}
      rows={tokens}
      rowKey={(token) => token.id}
      columns={[
        { header: t("apiTokens.name") },
        { header: t("apiTokens.kind"), className: "whitespace-nowrap" },
        { header: t("apiTokens.token"), className: "whitespace-nowrap" },
        { header: t("apiTokens.created") },
        { header: t("apiTokens.lastUsed") },
        { header: t("apiTokens.ends") },
        { header: t("users.actions"), hideHeader: true, className: "text-right" },
      ]}
      renderCells={(token) => {
        const created = toDate(token.createdAt);
        const used = toDate(token.lastUsedAt);
        const ends = toDate(token.expiresAt);
        const expired = ends !== undefined && ends <= new Date();
        return [
          token.name,
          t(`apiTokens.${kinds[token.kind] ?? "unknownKind"}`),
          <code key="hint">{t("apiTokens.hint", { hint: token.hint })}</code>,
          created && (
            <span key="created">
              {formatDateTime(created)}
              {token.createdByName && (
                <span className="block text-muted-foreground">
                  {t("apiTokens.createdBy", { name: token.createdByName })}
                </span>
              )}
            </span>
          ),
          used ? formatAgo(used) : t("apiTokens.never"),
          ends ? (
            <span key="ends">
              {expired && <Badge variant="destructive">{t("apiTokens.expired")}</Badge>}{" "}
              {formatDateTime(ends)}
            </span>
          ) : (
            t("apiTokens.endNone")
          ),
          <Button
            key="delete"
            variant="outline"
            size="sm"
            aria-label={t("apiTokens.deleteName", { name: token.name })}
            onClick={(event) => onDelete(token, event.currentTarget)}
          >
            {t("apiTokens.delete")}
          </Button>,
        ];
      }}
    />
  );
}

export function ApiTokensView() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const show = useNoticeStore((state) => state.show);
  const list = useQuery(ApiTokenService.method.listApiTokens);
  const remove = useMutation(ApiTokenService.method.deleteApiToken);
  const [creating, setCreating] = useState<HTMLElement>();
  const [deleting, setDeleting] = useState<{ token: ApiToken; button: HTMLElement }>();
  const createId = useId();

  if (!list.data) {
    return list.isError ? <LoadError error={list.error} onRetry={list.refetch} /> : <Loading />;
  }
  return (
    <div className="space-y-6">
      <Address apiUrl={list.data.apiUrl} />
      <Button id={createId} onClick={(event) => setCreating(event.currentTarget)}>
        {t("apiTokens.create")}
      </Button>
      <Tokens
        tokens={list.data.tokens}
        onDelete={(token, button) => setDeleting({ token, button })}
      />
      {creating && (
        <CreateDialog
          apiUrl={list.data.apiUrl}
          onClose={() => setCreating(undefined)}
          returnFocus={returnFocusTo(creating)}
        />
      )}
      {deleting && (
        <ConfirmDialog
          title={t("apiTokens.deleteTitle", { name: deleting.token.name })}
          description={t("apiTokens.deleteText")}
          confirmLabel={t("apiTokens.delete")}
          onConfirm={async () => {
            await remove.mutateAsync({ id: deleting.token.id });
            await queryClient.invalidateQueries();
            show(t("apiTokens.deleted", { name: deleting.token.name }));
          }}
          onClose={() => setDeleting(undefined)}
          returnFocus={returnFocusTo(deleting.button, `[id="${createId}"]`)}
        />
      )}
    </div>
  );
}
