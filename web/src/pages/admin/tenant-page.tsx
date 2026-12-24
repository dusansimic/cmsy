import { create } from "@bufbuild/protobuf";
import { createConnectQueryKey, useMutation, useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, NavLink, Outlet, useNavigate, useOutletContext, useParams } from "react-router";
import { useScopes } from "@/api/scope-context";
import { ScopeProvider } from "@/api/scope-provider";
import { DialogButtons, ModalDialog, returnFocusTo } from "@/components/dialogs";
import { useAppForm, useServerError, useValidators, validationLogic } from "@/components/form";
import { navLinkClass } from "@/components/page-frame";
import { PageHeading } from "@/components/page-heading";
import { LoadError, Loading } from "@/components/query-state";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import {
  type ListTenantsResponse,
  ListTenantsResponseSchema,
  type Tenant,
  TenantService,
} from "@/gen/cmsy/v1/tenants_pb";
import { slugPattern } from "@/lib/paths";
import { useNoticeStore } from "@/stores/notices";
import { UsersView } from "../shared/users-view";

export function useTenantRecord(): Tenant {
  return useOutletContext<Tenant>();
}

/** The frame of the pages of one tenant of the deployment admin. */
export function TenantPage() {
  const { t } = useTranslation();
  const { slug = "" } = useParams();
  const tenants = useQuery(TenantService.method.listTenants);
  const tenant = tenants.data?.tenants.find((item) => item.slug === slug);

  if (!tenant) {
    if (tenants.isError) {
      return <LoadError error={tenants.error} onRetry={tenants.refetch} />;
    }
    if (tenants.isFetching) {
      return <Loading />;
    }
    return (
      <div className="space-y-6">
        <PageHeading title={t("tenants.unknownTitle")}>{t("tenants.unknownText")}</PageHeading>
        <Link to="/admin" className={buttonVariants()}>
          {t("tenants.back")}
        </Link>
      </div>
    );
  }

  const base = `/admin/tenants/${tenant.slug}`;
  const sections = [
    { to: base, label: t("tenants.general"), end: true },
    { to: `${base}/provider`, label: t("tenants.provider"), end: false },
    { to: `${base}/users`, label: t("nav.users"), end: false },
  ];

  return (
    <div className="space-y-6">
      <Link to="/admin" className="inline-block rounded-sm text-sm underline underline-offset-4">
        {t("tenants.back")}
      </Link>
      <PageHeading title={tenant.name}>
        <span className="wrap-anywhere">/t/{tenant.slug}</span>
      </PageHeading>
      <nav aria-label={t("tenants.sections")} className="border-b pb-2">
        <ul className="-ml-2 flex flex-wrap gap-1">
          {sections.map((section) => (
            <li key={section.to}>
              <NavLink to={section.to} end={section.end} className={navLinkClass}>
                {section.label}
              </NavLink>
            </li>
          ))}
        </ul>
      </nav>
      <Outlet context={tenant} />
    </div>
  );
}

function RenameForm({ tenant }: { tenant: Tenant }) {
  const { t } = useTranslation();
  const scopes = useScopes();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const validators = useValidators();
  const server = useServerError();
  const show = useNoticeStore((state) => state.show);
  const update = useMutation(TenantService.method.updateTenant);

  const form = useAppForm({
    defaultValues: { name: tenant.name, slug: tenant.slug },
    validationLogic,
    onSubmit: async ({ value }) => {
      await server.run(
        async () => {
          const { tenant: saved } = await update.mutateAsync({ tenantId: tenant.id, ...value });
          if (saved) {
            // The list must have the new slug before the address changes.
            queryClient.setQueriesData(
              {
                queryKey: createConnectQueryKey({
                  schema: TenantService.method.listTenants,
                  cardinality: "finite",
                }),
              },
              (list: ListTenantsResponse | undefined) =>
                list &&
                create(ListTenantsResponseSchema, {
                  ...list,
                  tenants: list.tenants.map((item) => (item.id === saved.id ? saved : item)),
                }),
            );
          }
          if (value.slug !== tenant.slug) {
            scopes.forget(tenant.slug);
            await navigate(`/admin/tenants/${value.slug}`, { replace: true });
          }
          await queryClient.invalidateQueries();
          show(t("tenants.renamed"));
        },
        { [ErrorReason.SLUG_TAKEN]: "slug" },
      );
    },
  });

  return (
    <form.AppForm>
      <form.Form server={server}>
        <form.FormError />
        <form.AppField name="name" validators={{ onDynamic: validators.text(200) }}>
          {(field) => <field.TextField label={t("tenants.name")} autoComplete="off" required />}
        </form.AppField>
        <form.AppField name="slug" validators={{ onDynamic: validators.slug }}>
          {(field) => (
            <field.TextField
              label={t("fields.slug")}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              required
            />
          )}
        </form.AppField>
        <form.Subscribe selector={(state) => state.values.slug}>
          {(slug) =>
            slug !== tenant.slug &&
            slugPattern.test(slug) && (
              <Alert>
                <AlertTitle>{t("tenants.slugWarningTitle")}</AlertTitle>
                <AlertDescription className="wrap-anywhere">
                  {t("tenants.slugWarning", { previous: `/t/${tenant.slug}`, next: `/t/${slug}` })}
                </AlertDescription>
              </Alert>
            )
          }
        </form.Subscribe>
        <form.SubmitButton>{t("common.save")}</form.SubmitButton>
      </form.Form>
    </form.AppForm>
  );
}

// The server has the same ranges.
const maxTypesLimit = 500;
const maxFieldsLimit = 300;
const maxBlockTypesLimit = 500;

function LimitsForm({ tenant }: { tenant: Tenant }) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const server = useServerError();
  const show = useNoticeStore((state) => state.show);
  const save = useMutation(TenantService.method.setTenantLimits);

  const form = useAppForm({
    defaultValues: {
      maxContentTypes: String(tenant.limits?.maxContentTypes ?? ""),
      maxFields: String(tenant.limits?.maxFields ?? ""),
      maxBlockTypes: String(tenant.limits?.maxBlockTypes ?? ""),
    },
    validationLogic,
    onSubmit: async ({ value }) => {
      await server.run(async () => {
        await save.mutateAsync({
          tenantId: tenant.id,
          limits: {
            maxContentTypes: Number(value.maxContentTypes),
            maxFields: Number(value.maxFields),
            maxBlockTypes: Number(value.maxBlockTypes),
          },
        });
        await queryClient.invalidateQueries();
        show(t("tenants.limitsSaved"));
      });
    },
  });

  const limit =
    (max: number) =>
    ({ value }: { value: string }) =>
      /^[0-9]+$/.test(value) && Number(value) >= 1 && Number(value) <= max
        ? undefined
        : t("validation.wholeNumber", { min: 1, max });

  return (
    <form.AppForm>
      <form.Form server={server}>
        <form.FormError />
        <form.AppField name="maxContentTypes" validators={{ onDynamic: limit(maxTypesLimit) }}>
          {(field) => (
            <field.TextField
              label={t("tenants.maxTypes")}
              inputMode="numeric"
              autoComplete="off"
              required
            />
          )}
        </form.AppField>
        <form.AppField name="maxBlockTypes" validators={{ onDynamic: limit(maxBlockTypesLimit) }}>
          {(field) => (
            <field.TextField
              label={t("tenants.maxBlockTypes")}
              inputMode="numeric"
              autoComplete="off"
              required
            />
          )}
        </form.AppField>
        <form.AppField name="maxFields" validators={{ onDynamic: limit(maxFieldsLimit) }}>
          {(field) => (
            <field.TextField
              label={t("tenants.maxFields")}
              help={t("tenants.limitsHelp")}
              inputMode="numeric"
              autoComplete="off"
              required
            />
          )}
        </form.AppField>
        <form.SubmitButton>{t("tenants.saveLimits")}</form.SubmitButton>
      </form.Form>
    </form.AppForm>
  );
}

function DeleteDialog({
  tenant,
  button,
  onClose,
}: {
  tenant: Tenant;
  button: HTMLElement;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const scopes = useScopes();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const server = useServerError();
  const show = useNoticeStore((state) => state.show);
  const remove = useMutation(TenantService.method.deleteTenant);

  const form = useAppForm({
    defaultValues: { confirmSlug: "" },
    validationLogic,
    onSubmit: async ({ value }) => {
      await server.run(
        async () => {
          await remove.mutateAsync({ tenantId: tenant.id, confirmSlug: value.confirmSlug });
          // A new tenant can get this slug. It must not see this data.
          scopes.forget(tenant.slug);
          await navigate("/admin");
          await queryClient.invalidateQueries();
          show(t("tenants.deleted", { name: tenant.name }));
        },
        { [ErrorReason.SLUG_MISMATCH]: "confirmSlug" },
      );
    },
  });

  return (
    <ModalDialog
      title={t("tenants.deleteTitle", { name: tenant.name })}
      description={t("tenants.deleteText", { name: tenant.name })}
      onClose={onClose}
      returnFocus={returnFocusTo(button)}
    >
      <form.AppForm>
        <form.Form server={server}>
          <form.FormError />
          <form.AppField
            name="confirmSlug"
            validators={{
              onDynamic: ({ value }) =>
                value === tenant.slug ? undefined : t("errors.reason.SLUG_MISMATCH"),
            }}
          >
            {(field) => (
              <field.TextField
                label={t("tenants.deleteConfirm", { slug: tenant.slug })}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                required
              />
            )}
          </form.AppField>
          <DialogButtons onCancel={onClose}>
            <form.SubmitButton variant="destructive">{t("tenants.delete")}</form.SubmitButton>
          </DialogButtons>
        </form.Form>
      </form.AppForm>
    </ModalDialog>
  );
}

export function TenantGeneralPage() {
  const { t } = useTranslation();
  const tenant = useTenantRecord();
  const [button, setButton] = useState<HTMLElement>();
  const renameId = useId();
  const limitsId = useId();
  const deleteId = useId();

  return (
    <div className="max-w-lg space-y-8">
      <section aria-labelledby={renameId} className="space-y-4">
        <h2 id={renameId} className="text-lg font-medium">
          {t("tenants.renameSection")}
        </h2>
        <RenameForm key={tenant.id} tenant={tenant} />
      </section>
      <section aria-labelledby={limitsId} className="space-y-4 border-t pt-6">
        <h2 id={limitsId} className="text-lg font-medium">
          {t("tenants.limitsSection")}
        </h2>
        <LimitsForm key={tenant.id} tenant={tenant} />
      </section>
      <section aria-labelledby={deleteId} className="space-y-3 border-t pt-6">
        <h2 id={deleteId} className="text-lg font-medium">
          {t("tenants.deleteSection")}
        </h2>
        <p className="text-sm text-muted-foreground">{t("tenants.deleteLead")}</p>
        <Button variant="destructive" onClick={(event) => setButton(event.currentTarget)}>
          {t("tenants.delete")}
        </Button>
        {button && (
          <DeleteDialog tenant={tenant} button={button} onClose={() => setButton(undefined)} />
        )}
      </section>
    </div>
  );
}

export function TenantUsersPage() {
  const { t } = useTranslation();
  const tenant = useTenantRecord();
  const id = useId();

  return (
    <ScopeProvider deployment tenant={tenant.slug}>
      <section aria-labelledby={id} className="space-y-4">
        <h2 id={id} className="text-lg font-medium wrap-anywhere">
          {t("users.titleTenant", { tenant: tenant.name })}
        </h2>
        <UsersView />
      </section>
    </ScopeProvider>
  );
}
