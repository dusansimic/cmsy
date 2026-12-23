import { create } from "@bufbuild/protobuf";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
  useTransport,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ScopeProvider } from "@/api/scope-provider";
import { CopyField } from "@/components/copy-field";
import { ConfirmDialog, returnFocusTo } from "@/components/dialogs";
import { useAppForm, useServerError, useValidators, validationLogic } from "@/components/form";
import { LoadError, Loading } from "@/components/query-state";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  type GetProviderResponse,
  GetProviderResponseSchema,
  ProviderPreset,
  ProviderService,
} from "@/gen/cmsy/v1/providers_pb";
import { useNoticeStore } from "@/stores/notices";
import { ProviderTest } from "./provider-test";
import {
  changesIssuer,
  domainPattern,
  parseDomains,
  presetFields,
  toPreset,
  toRequest,
  toValues,
} from "./provider-values";
import { useTenantRecord } from "./tenant-page";

function ProviderForm({ data }: { data: GetProviderResponse }) {
  const { t } = useTranslation();
  const tenant = useTenantRecord();
  const queryClient = useQueryClient();
  const transport = useTransport();
  const validators = useValidators();
  const server = useServerError();
  const show = useNoticeStore((state) => state.show);
  const save = useMutation(ProviderService.method.saveProvider);
  const remove = useMutation(ProviderService.method.deleteProvider);
  const [deleting, setDeleting] = useState<HTMLElement>();
  const { settings, callbackUrl } = data;

  /** The page shows what the server has now. */
  const setData = (next: Omit<GetProviderResponse, "$typeName">) =>
    queryClient.setQueryData(
      createConnectQueryKey({
        schema: ProviderService.method.getProvider,
        input: {},
        transport,
        cardinality: "finite",
      }),
      create(GetProviderResponseSchema, next),
    );

  const form = useAppForm({
    defaultValues: toValues(settings),
    validationLogic,
    onSubmit: async ({ value, formApi }) => {
      await server.run(async () => {
        const saved = await save.mutateAsync(toRequest(value));
        setData({ settings: saved.settings, callbackUrl: saved.callbackUrl });
        // This also removes the secret from the field.
        formApi.reset(toValues(saved.settings));
        show(
          saved.removedConnections > 0
            ? t("provider.savedDisconnected", { count: saved.removedConnections })
            : t("provider.saved"),
        );
      });
    },
  });

  const url = ({ value }: { value: string }) =>
    validators.text(500)({ value }) ??
    (/^https?:\/\/[^/\s]/.test(value.trim()) ? undefined : t("validation.url"));

  const domains = ({ value }: { value: string }) => {
    const list = parseDomains(value);
    const wrong = list.find((domain) => domain.length > 253 || !domainPattern.test(domain));
    if (wrong !== undefined) {
      return t("validation.domain", { domain: wrong });
    }
    return list.length > 50 ? t("validation.tooManyDomains") : undefined;
  };

  return (
    <>
      <CopyField
        label={t("provider.callback")}
        value={callbackUrl}
        help={t("provider.callbackHelp")}
      />
      <form.AppForm>
        <form.Form server={server}>
          <form.FormError />
          <form.AppField name="preset">
            {(field) => (
              <field.SelectField
                label={t("provider.preset")}
                options={[
                  {
                    value: String(ProviderPreset.AUTHENTIK),
                    label: t("provider.presets.authentik"),
                  },
                  {
                    value: String(ProviderPreset.KEYCLOAK),
                    label: t("provider.presets.keycloak"),
                  },
                  { value: String(ProviderPreset.GOOGLE), label: t("provider.presets.google") },
                  { value: String(ProviderPreset.OIDC), label: t("provider.presets.oidc") },
                ]}
              />
            )}
          </form.AppField>
          <form.Subscribe selector={(state) => toPreset(state.values.preset)}>
            {(preset) => {
              const fields = presetFields(preset);
              const authentik = preset === ProviderPreset.AUTHENTIK;
              return (
                <>
                  {authentik && (
                    <Alert role="note">
                      <AlertDescription>{t("provider.keyHint")}</AlertDescription>
                    </Alert>
                  )}
                  {fields.address && (
                    <form.AppField name="address" validators={{ onDynamic: url }}>
                      {(field) => (
                        <field.TextField
                          label={t("provider.address")}
                          help={
                            authentik
                              ? t("provider.authentikAddressHelp")
                              : t("provider.keycloakAddressHelp")
                          }
                          type="url"
                          autoComplete="off"
                          required
                        />
                      )}
                    </form.AppField>
                  )}
                  {fields.application && (
                    <form.AppField
                      name="application"
                      validators={{ onDynamic: validators.text(200) }}
                    >
                      {(field) => (
                        <field.TextField
                          label={authentik ? t("provider.applicationSlug") : t("provider.realm")}
                          autoComplete="off"
                          autoCapitalize="none"
                          spellCheck={false}
                          required
                        />
                      )}
                    </form.AppField>
                  )}
                  {fields.issuer && (
                    <form.AppField name="issuer" validators={{ onDynamic: url }}>
                      {(field) => (
                        <field.TextField
                          label={t("provider.issuer")}
                          help={t("provider.issuerHelp")}
                          type="url"
                          autoComplete="off"
                          required
                        />
                      )}
                    </form.AppField>
                  )}
                </>
              );
            }}
          </form.Subscribe>
          <form.AppField name="clientId" validators={{ onDynamic: validators.text(500) }}>
            {(field) => (
              <field.TextField
                label={t("provider.clientId")}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                required
              />
            )}
          </form.AppField>
          <form.AppField
            name="clientSecret"
            validators={{
              onDynamic: settings?.clientSecretSet
                ? validators.optionalText(2000)
                : validators.text(2000),
            }}
          >
            {(field) => (
              <field.PasswordField
                label={t("provider.clientSecret")}
                help={settings?.clientSecretSet ? t("provider.secretSaved") : undefined}
                // Not the password of the admin: the password manager must not fill it.
                autoComplete="new-password"
                required={!settings?.clientSecretSet}
              />
            )}
          </form.AppField>
          <form.AppField
            name="buttonLabel"
            validators={{ onDynamic: validators.optionalText(100) }}
          >
            {(field) => (
              <field.TextField
                label={t("provider.buttonLabel")}
                help={t("provider.buttonLabelHelp")}
                autoComplete="off"
              />
            )}
          </form.AppField>
          <form.AppField name="trustEmails">
            {(field) => (
              <field.CheckboxField
                label={t("provider.trustEmails")}
                help={t("provider.trustEmailsHelp")}
              />
            )}
          </form.AppField>
          <form.AppField name="domains" validators={{ onDynamic: domains }}>
            {(field) => (
              <field.TextareaField label={t("provider.domains")} help={t("provider.domainsHelp")} />
            )}
          </form.AppField>
          <form.AppField name="enabled">
            {(field) => <field.CheckboxField label={t("provider.enabled")} />}
          </form.AppField>
          <form.Subscribe selector={(state) => state.values}>
            {(values) => (
              // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- <output> cannot contain blocks.
              <div role="status" className="space-y-3 empty:hidden">
                {toPreset(values.preset) === ProviderPreset.AUTHENTIK &&
                  !values.trustEmails &&
                  parseDomains(values.domains).length > 0 && (
                    <Alert role="note">
                      <AlertTitle>{t("provider.trustWarningTitle")}</AlertTitle>
                      <AlertDescription>{t("provider.trustWarning")}</AlertDescription>
                    </Alert>
                  )}
                {settings && changesIssuer(values, settings) && (
                  <Alert role="note" variant="destructive">
                    <AlertTitle>{t("provider.issuerWarningTitle")}</AlertTitle>
                    <AlertDescription>{t("provider.issuerWarning")}</AlertDescription>
                  </Alert>
                )}
              </div>
            )}
          </form.Subscribe>
          <div className="flex flex-wrap justify-between gap-2">
            <form.SubmitButton>{t("provider.save")}</form.SubmitButton>
            {settings && (
              <Button
                type="button"
                variant="destructive"
                onClick={(event) => setDeleting(event.currentTarget)}
              >
                {t("provider.delete")}
              </Button>
            )}
          </div>
        </form.Form>
      </form.AppForm>
      {settings && (
        <form.Subscribe selector={(state) => state.isDefaultValue}>
          {(unchanged) => <ProviderTest changed={!unchanged} />}
        </form.Subscribe>
      )}
      {deleting && (
        <ConfirmDialog
          title={t("provider.deleteTitle", { tenant: tenant.name })}
          description={t("provider.deleteText")}
          confirmLabel={t("provider.delete")}
          onConfirm={async () => {
            await remove.mutateAsync({});
            setData({ settings: undefined, callbackUrl });
            form.reset(toValues(undefined));
            show(t("provider.deleted"));
          }}
          onClose={() => setDeleting(undefined)}
          returnFocus={returnFocusTo(deleting)}
        />
      )}
    </>
  );
}

function Provider() {
  const provider = useQuery(
    ProviderService.method.getProvider,
    {},
    {
      // A refetch must not replace values that the admin types.
      refetchOnWindowFocus: false,
    },
  );

  if (!provider.data) {
    return provider.isError ? (
      <LoadError error={provider.error} onRetry={provider.refetch} />
    ) : (
      <Loading />
    );
  }
  return <ProviderForm data={provider.data} />;
}

export function ProviderPage() {
  const { t } = useTranslation();
  const tenant = useTenantRecord();

  return (
    <ScopeProvider deployment tenant={tenant.slug}>
      <div className="max-w-lg space-y-6">
        <div className="space-y-1">
          <h2 className="text-lg font-medium">{t("provider.title")}</h2>
          <p className="text-sm text-muted-foreground">
            {t("provider.lead", { tenant: tenant.name })}
          </p>
        </div>
        <Provider />
      </div>
    </ScopeProvider>
  );
}
