import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { DataTable } from "@/components/data-table";
import { DialogButtons, ModalDialog, returnFocusTo } from "@/components/dialogs";
import { useAppForm, useServerError, useValidators, validationLogic } from "@/components/form";
import { PageHeading } from "@/components/page-heading";
import { EmptyState, LoadError, Loading } from "@/components/query-state";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { TenantService } from "@/gen/cmsy/v1/tenants_pb";
import { languageName } from "@/lib/language";
import { slugify } from "@/lib/slug";
import { useNoticeStore } from "@/stores/notices";

function CreateDialog({ button, onClose }: { button: HTMLElement; onClose: () => void }) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const validators = useValidators();
  const server = useServerError();
  const show = useNoticeStore((state) => state.show);
  const create = useMutation(TenantService.method.createTenant);
  // The slug follows the name until the user changes the slug.
  const madeSlug = useRef("");

  const form = useAppForm({
    defaultValues: { name: "", slug: "", defaultLocale: "en" },
    validationLogic,
    onSubmit: async ({ value }) => {
      await server.run(
        async () => {
          await create.mutateAsync({
            ...value,
            defaultLocaleName: languageName(value.defaultLocale),
          });
          await queryClient.invalidateQueries();
          show(t("tenants.created", { name: value.name }));
          onClose();
        },
        { [ErrorReason.SLUG_TAKEN]: "slug" },
      );
    },
  });

  return (
    <ModalDialog
      title={t("tenants.addTitle")}
      onClose={onClose}
      returnFocus={returnFocusTo(button)}
    >
      <form.AppForm>
        <form.Form server={server}>
          <form.FormError />
          <form.AppField
            name="name"
            validators={{ onDynamic: validators.text(200) }}
            listeners={{
              onChange: ({ value }) => {
                if (form.getFieldValue("slug") === madeSlug.current) {
                  madeSlug.current = slugify(value);
                  form.setFieldValue("slug", madeSlug.current);
                }
              },
            }}
          >
            {(field) => <field.TextField label={t("tenants.name")} autoComplete="off" required />}
          </form.AppField>
          <form.Subscribe selector={(state) => state.values.slug}>
            {(slug) => (
              <form.AppField name="slug" validators={{ onDynamic: validators.slug }}>
                {(field) => (
                  <field.TextField
                    label={t("fields.slug")}
                    help={t("tenants.slugHelp", {
                      address: `${window.location.host}/t/${slug || "…"}`,
                    })}
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    required
                  />
                )}
              </form.AppField>
            )}
          </form.Subscribe>
          <form.AppField name="defaultLocale" validators={{ onDynamic: validators.locale }}>
            {(field) => (
              <field.TextField
                label={t("tenants.locale")}
                help={t("tenants.localeHelp")}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                required
              />
            )}
          </form.AppField>
          <DialogButtons onCancel={onClose}>
            <form.SubmitButton>{t("tenants.create")}</form.SubmitButton>
          </DialogButtons>
        </form.Form>
      </form.AppForm>
    </ModalDialog>
  );
}

/** More tables than this make a backup slow. */
const manyTables = 10_000n;

function TableCount({ count }: { count: bigint }) {
  const { t } = useTranslation();

  return (
    <div className="space-y-3">
      <p className="text-sm text-muted-foreground">
        {t("tenants.tables", { number: count.toLocaleString("en") })}
      </p>
      {count >= manyTables && (
        <Alert role="note">
          <AlertTitle>{t("tenants.tablesWarningTitle")}</AlertTitle>
          <AlertDescription>{t("tenants.tablesWarning")}</AlertDescription>
        </Alert>
      )}
    </div>
  );
}

export function TenantsPage() {
  const { t } = useTranslation();
  const tenants = useQuery(TenantService.method.listTenants);
  const [button, setButton] = useState<HTMLElement>();

  const content = () => {
    if (!tenants.data) {
      return tenants.isError ? (
        <LoadError error={tenants.error} onRetry={tenants.refetch} />
      ) : (
        <Loading />
      );
    }
    if (tenants.data.tenants.length === 0) {
      return <EmptyState title={t("tenants.emptyTitle")} text={t("tenants.emptyText")} />;
    }
    return (
      <DataTable
        label={t("tenants.title")}
        rows={tenants.data.tenants}
        rowKey={(tenant) => tenant.id}
        columns={[
          { header: t("tenants.name") },
          { header: t("fields.slug") },
          { header: t("tenants.users") },
          { header: t("tenants.waiting") },
          { header: t("tenants.state") },
        ]}
        renderCells={(tenant) => [
          <Link
            key="name"
            to={`/admin/tenants/${tenant.slug}`}
            className="rounded-sm font-medium underline underline-offset-4"
          >
            {tenant.name}
          </Link>,
          tenant.slug,
          String(tenant.userCount),
          String(tenant.pendingCount),
          <Badge key="state" variant={tenant.online ? "outline" : "destructive"}>
            {tenant.online ? t("tenants.online") : t("tenants.offline")}
          </Badge>,
        ]}
      />
    );
  };

  return (
    <div className="space-y-6">
      <PageHeading title={t("tenants.title")} />
      <Button onClick={(event) => setButton(event.currentTarget)}>{t("tenants.add")}</Button>
      {content()}
      {tenants.data && <TableCount count={tenants.data.tableCount} />}
      {button && <CreateDialog button={button} onClose={() => setButton(undefined)} />}
    </div>
  );
}
