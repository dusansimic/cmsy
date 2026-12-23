import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useSearchParams } from "react-router";
import { errorDetail } from "@/api/errors";
import { useScope, useScopes } from "@/api/scope-context";
import { ScopeProvider } from "@/api/scope-provider";
import { useErrorText } from "@/api/use-error-text";
import { useAppForm, useServerError, useValidators, validationLogic } from "@/components/form";
import { PageFrame } from "@/components/page-frame";
import { PageHeading } from "@/components/page-heading";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { AuthService, SetupService } from "@/gen/cmsy/v1/auth_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { browser } from "@/lib/browser";
import { homePath, returnPath } from "@/lib/paths";
import { useProviderErrorText } from "@/lib/provider-error";
import { useTenant } from "./tenant-context";

function ProviderButton({ label }: { label: string }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const start = useMutation(AuthService.method.startProviderLogin, {
    onSuccess: ({ url }) => browser.assign(url),
  });

  return (
    <div className="space-y-3">
      <p className="text-center text-sm text-muted-foreground">{t("login.or")}</p>
      <Button
        variant="outline"
        className="h-auto min-h-8 w-full py-1 whitespace-normal"
        disabled={start.isPending}
        focusableWhenDisabled
        onClick={() => start.mutate({})}
      >
        {t("login.provider", { label })}
      </Button>
      {start.isError && (
        <Alert variant="destructive">
          <AlertDescription>{errorText(start.error)}</AlertDescription>
        </Alert>
      )}
    </div>
  );
}

function LoginForm() {
  const { t } = useTranslation();
  const scope = useScope();
  const scopes = useScopes();
  const navigate = useNavigate();
  const [search] = useSearchParams();
  const validators = useValidators();
  const server = useServerError();
  const login = useMutation(AuthService.method.login);
  // After the first submit, the error of the address is not current.
  const [providerError, setProviderError] = useState(search.get("error"));
  const providerErrorText = useProviderErrorText();

  const form = useAppForm({
    defaultValues: { email: "", password: "" },
    validationLogic,
    onSubmit: async ({ value }) => {
      setProviderError(null);
      await server.run(async () => {
        try {
          await login.mutateAsync({ email: value.email.trim(), password: value.password });
        } catch (error) {
          if (errorDetail(error)?.reason === ErrorReason.ACCOUNT_PENDING && scope.tenant) {
            await navigate(`${homePath(scope)}/waiting`);
            return;
          }
          throw error;
        }
        scopes.reset();
        await navigate(returnPath(search.get("next"), scope), { replace: true });
      });
    },
  });

  return (
    <>
      {providerError && (
        <Alert variant="destructive">
          <AlertTitle>{t("login.failedTitle")}</AlertTitle>
          <AlertDescription>{providerErrorText(providerError)}</AlertDescription>
        </Alert>
      )}
      <form.AppForm>
        <form.Form server={server}>
          <form.FormError />
          <form.AppField name="email" validators={{ onDynamic: validators.required }}>
            {(field) => (
              <field.TextField
                label={t("fields.email")}
                type="email"
                autoComplete="username"
                autoCapitalize="none"
                spellCheck={false}
                required
              />
            )}
          </form.AppField>
          <form.AppField name="password" validators={{ onDynamic: validators.required }}>
            {(field) => (
              <field.PasswordField
                label={t("fields.password")}
                autoComplete="current-password"
                required
              />
            )}
          </form.AppField>
          <form.SubmitButton className="w-full">{t("login.submit")}</form.SubmitButton>
        </form.Form>
      </form.AppForm>
    </>
  );
}

function TenantLogin() {
  const { t } = useTranslation();
  const tenant = useTenant();

  return (
    <div className="space-y-6">
      <PageHeading title={t("login.titleTenant", { tenant: tenant?.tenantName ?? "" })} />
      <LoginForm />
      {tenant?.providerLabel && <ProviderButton label={tenant.providerLabel} />}
      <p className="text-sm text-muted-foreground">{t("login.forgot")}</p>
    </div>
  );
}

export function TenantLoginPage() {
  const scope = useScope();

  return (
    <PageFrame home={homePath(scope)}>
      <TenantLogin />
    </PageFrame>
  );
}

function AdminLogin() {
  const { t } = useTranslation();
  const setup = useQuery(SetupService.method.getSetupState, {}, { meta: { public: true } });

  return (
    <div className="space-y-6">
      <PageHeading title={t("login.title")}>{t("login.adminLead")}</PageHeading>
      {setup.data?.setupRequired ? (
        <Alert>
          <AlertDescription>
            <Link to="/setup">{t("login.setupNeeded")}</Link>
          </AlertDescription>
        </Alert>
      ) : (
        <>
          <LoginForm />
          <p className="text-sm text-muted-foreground">{t("login.forgotAdmin")}</p>
        </>
      )}
    </div>
  );
}

export function AdminLoginPage() {
  return (
    <ScopeProvider deployment>
      <PageFrame>
        <AdminLogin />
      </PageFrame>
    </ScopeProvider>
  );
}
