import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { MoreHorizontal } from "lucide-react";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useErrorText } from "@/api/use-error-text";
import { DataTable } from "@/components/data-table";
import {
  ConfirmDialog,
  DialogButtons,
  ModalDialog,
  type ReturnFocus,
  rendered,
  returnFocusTo,
} from "@/components/dialogs";
import { useAppForm, useServerError, useValidators, validationLogic } from "@/components/form";
import { PageHeading } from "@/components/page-heading";
import { LoadError, Loading } from "@/components/query-state";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { type Locale, LocaleService } from "@/gen/cmsy/v1/locales_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { languageName } from "@/lib/language";
import { useNoticeStore } from "@/stores/notices";
import { useMe } from "../shared/me";

interface DialogProps {
  onClose: () => void;
  returnFocus: ReturnFocus;
}

function AddDialog({ onClose, returnFocus }: DialogProps) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const validators = useValidators();
  const server = useServerError();
  const show = useNoticeStore((state) => state.show);
  const add = useMutation(LocaleService.method.addLocale);
  // The name follows the code until the user changes the name.
  const madeName = useRef("");

  const form = useAppForm({
    defaultValues: { code: "", name: "" },
    validationLogic,
    onSubmit: async ({ value }) => {
      await server.run(
        async () => {
          await add.mutateAsync(value);
          await queryClient.invalidateQueries();
          show(t("languages.added", { name: value.name }));
          onClose();
        },
        { [ErrorReason.NAME_TAKEN]: "code" },
      );
    },
  });

  return (
    <ModalDialog title={t("languages.addTitle")} onClose={onClose} returnFocus={returnFocus}>
      <form.AppForm>
        <form.Form server={server}>
          <form.FormError />
          <form.AppField
            name="code"
            validators={{ onDynamic: validators.locale }}
            listeners={{
              onChange: ({ value }) => {
                if (form.getFieldValue("name") === madeName.current) {
                  madeName.current = languageName(value);
                  form.setFieldValue("name", madeName.current);
                }
              },
            }}
          >
            {(field) => (
              <field.TextField
                label={t("languages.code")}
                help={t("languages.codeHelp")}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                required
              />
            )}
          </form.AppField>
          <form.AppField name="name" validators={{ onDynamic: validators.text(100) }}>
            {(field) => <field.TextField label={t("languages.name")} autoComplete="off" required />}
          </form.AppField>
          <DialogButtons onCancel={onClose}>
            <form.SubmitButton>{t("languages.add")}</form.SubmitButton>
          </DialogButtons>
        </form.Form>
      </form.AppForm>
    </ModalDialog>
  );
}

function RenameDialog({ locale, onClose, returnFocus }: DialogProps & { locale: Locale }) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const validators = useValidators();
  const server = useServerError();
  const show = useNoticeStore((state) => state.show);
  const update = useMutation(LocaleService.method.updateLocale);

  const form = useAppForm({
    defaultValues: { name: locale.name },
    validationLogic,
    onSubmit: async ({ value }) => {
      // Only a change goes to the server, so that this old form cannot undo the
      // change of another user.
      if (value.name === locale.name) {
        onClose();
        return;
      }
      await server.run(async () => {
        await update.mutateAsync({ code: locale.code, name: value.name });
        await queryClient.invalidateQueries();
        show(t("languages.renamed", { name: value.name }));
        onClose();
      });
    },
  });

  return (
    <ModalDialog
      title={t("languages.renameTitle", { name: locale.name })}
      onClose={onClose}
      returnFocus={returnFocus}
    >
      <form.AppForm>
        <form.Form server={server}>
          <form.FormError />
          <form.AppField name="name" validators={{ onDynamic: validators.text(100) }}>
            {(field) => <field.TextField label={t("languages.name")} autoComplete="off" required />}
          </form.AppField>
          <DialogButtons onCancel={onClose}>
            <form.SubmitButton>{t("common.save")}</form.SubmitButton>
          </DialogButtons>
        </form.Form>
      </form.AppForm>
    </ModalDialog>
  );
}

function DeleteDialog({ locale, onClose, returnFocus }: DialogProps & { locale: Locale }) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const server = useServerError();
  const show = useNoticeStore((state) => state.show);
  const remove = useMutation(LocaleService.method.deleteLocale);
  // Each opening reads the number again.
  const plan = useQuery(
    LocaleService.method.planLocaleDeletion,
    { code: locale.code },
    { gcTime: 0 },
  );

  const form = useAppForm({
    defaultValues: { confirmCode: "" },
    validationLogic,
    onSubmit: async ({ value }) => {
      await server.run(
        async () => {
          await remove.mutateAsync({ code: locale.code, confirmCode: value.confirmCode });
          await queryClient.invalidateQueries();
          show(t("languages.deleted", { name: locale.name }));
          await rendered();
          onClose();
        },
        { [ErrorReason.NAME_MISMATCH]: "confirmCode" },
      );
    },
  });

  return (
    <ModalDialog
      title={t("languages.deleteTitle", { name: locale.name })}
      description={t("languages.deleteText")}
      onClose={onClose}
      returnFocus={returnFocus}
    >
      {plan.data ? (
        <>
          <p>{t("languages.deleteEntries", { count: Number(plan.data.entryCount) })}</p>
          <form.AppForm>
            <form.Form server={server}>
              <form.FormError />
              <form.AppField
                name="confirmCode"
                validators={{
                  onDynamic: ({ value }) =>
                    value === locale.code ? undefined : t("languages.codeMismatch"),
                }}
              >
                {(field) => (
                  <field.TextField
                    label={t("languages.deleteConfirm", { code: locale.code })}
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    required
                  />
                )}
              </form.AppField>
              <DialogButtons onCancel={onClose}>
                <form.SubmitButton variant="destructive">{t("languages.delete")}</form.SubmitButton>
              </DialogButtons>
            </form.Form>
          </form.AppForm>
        </>
      ) : plan.isError ? (
        <LoadError error={plan.error} onRetry={plan.refetch} />
      ) : (
        <Loading />
      )}
    </ModalDialog>
  );
}

type Action = "rename" | "hide" | "default" | "delete";

interface Selected {
  action: Action;
  locale: Locale;
  button: HTMLElement;
}

function RowActions({
  locale,
  onSelect,
}: {
  locale: Locale;
  onSelect: (selected: Selected) => void;
}) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const queryClient = useQueryClient();
  const show = useNoticeStore((state) => state.show);
  const { user } = useMe();
  const update = useMutation(LocaleService.method.updateLocale);
  const [trigger, setTrigger] = useState<HTMLButtonElement | null>(null);

  const item = (action: Action, label: string, destructive = false) => (
    <DropdownMenuItem
      variant={destructive ? "destructive" : "default"}
      onClick={() => trigger && onSelect({ action, locale, button: trigger })}
    >
      {label}
    </DropdownMenuItem>
  );
  const unhide = async () => {
    try {
      await update.mutateAsync({ code: locale.code, hidden: false });
      await queryClient.invalidateQueries();
      show(t("languages.shown", { name: locale.name }));
    } catch (error) {
      show(errorText(error));
    }
  };

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        ref={setTrigger}
        render={<Button variant="ghost" size="icon" />}
        aria-label={t("users.actionsFor", { name: locale.name })}
      >
        <MoreHorizontal aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-auto min-w-48">
        {item("rename", t("languages.rename"))}
        {!locale.isDefault && !locale.hidden && item("default", t("languages.makeDefault"))}
        {!locale.isDefault && !locale.hidden && item("hide", t("languages.hide"))}
        {locale.hidden && (
          <DropdownMenuItem onClick={() => void unhide()}>{t("languages.show")}</DropdownMenuItem>
        )}
        {locale.hidden && user?.role === Role.ADMIN && item("delete", t("languages.delete"), true)}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function LanguagesPage() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const show = useNoticeStore((state) => state.show);
  const list = useQuery(LocaleService.method.listLocales);
  const update = useMutation(LocaleService.method.updateLocale);
  const setDefault = useMutation(LocaleService.method.setDefaultLocale);
  const [adding, setAdding] = useState<HTMLElement>();
  const [selected, setSelected] = useState<Selected>();

  const content = () => {
    if (!list.data) {
      return list.isError ? <LoadError error={list.error} onRetry={list.refetch} /> : <Loading />;
    }
    return (
      <DataTable
        label={t("languages.title")}
        rows={list.data.locales}
        rowKey={(locale) => locale.code}
        rowClassName={(locale) => (locale.hidden ? "bg-muted/50 text-muted-foreground" : undefined)}
        columns={[
          { header: t("languages.name") },
          { header: t("languages.code") },
          { header: t("languages.state") },
          { header: t("users.actions"), hideHeader: true, className: "text-right" },
        ]}
        renderCells={(locale) => [
          locale.name,
          <code key="code">{locale.code}</code>,
          (locale.isDefault || locale.hidden) && (
            <span key="state" className="inline-flex flex-wrap justify-end gap-1">
              {locale.isDefault && <Badge>{t("languages.default")}</Badge>}
              {locale.hidden && <Badge variant="secondary">{t("languages.hidden")}</Badge>}
            </span>
          ),
          <div key="actions" data-locale={locale.code}>
            <RowActions locale={locale} onSelect={setSelected} />
          </div>,
        ]}
      />
    );
  };

  const dialog = () => {
    if (!selected) {
      return null;
    }
    const { action, locale, button } = selected;
    const props = {
      onClose: () => setSelected(undefined),
      returnFocus: returnFocusTo(button, `[data-locale="${locale.code}"] button`),
    };
    switch (action) {
      case "rename":
        return <RenameDialog locale={locale} {...props} />;
      case "delete":
        return <DeleteDialog locale={locale} {...props} />;
      case "hide":
        return (
          <ConfirmDialog
            title={t("languages.hideTitle", { name: locale.name })}
            description={t("languages.hideText")}
            confirmLabel={t("languages.hide")}
            destructive={false}
            onConfirm={async () => {
              await update.mutateAsync({ code: locale.code, hidden: true });
              await queryClient.invalidateQueries();
              show(t("languages.hiddenDone", { name: locale.name }));
            }}
            {...props}
          />
        );
      case "default":
      // The default is for the linter.
      default:
        return (
          <ConfirmDialog
            title={t("languages.defaultTitle", { name: locale.name })}
            description={t("languages.defaultText")}
            confirmLabel={t("languages.makeDefault")}
            destructive={false}
            onConfirm={async () => {
              await setDefault.mutateAsync({ code: locale.code });
              await queryClient.invalidateQueries();
              show(t("languages.defaultDone", { name: locale.name }));
            }}
            {...props}
          />
        );
    }
  };

  return (
    <div className="space-y-6">
      <PageHeading title={t("languages.title")}>{t("languages.lead")}</PageHeading>
      <Button onClick={(event) => setAdding(event.currentTarget)}>{t("languages.add")}</Button>
      {content()}
      {adding && (
        <AddDialog onClose={() => setAdding(undefined)} returnFocus={returnFocusTo(adding)} />
      )}
      {dialog()}
    </div>
  );
}
