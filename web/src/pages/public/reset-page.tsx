import { useMutation } from "@connectrpc/connect-query";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { errorDetail } from "@/api/errors";
import { useScope, useScopes } from "@/api/scope-context";
import { ScopeProvider } from "@/api/scope-provider";
import { useAppForm, useServerError, useValidators, validationLogic } from "@/components/form";
import { PageFrame } from "@/components/page-frame";
import { PageHeading } from "@/components/page-heading";
import { AuthService } from "@/gen/cmsy/v1/auth_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { homePath } from "@/lib/paths";
import { useLinkToken } from "@/lib/use-link-token";
import { LinkMissing } from "./link-missing";

function ResetForm({ token }: { token: string }) {
  const { t } = useTranslation();
  const scope = useScope();
  const scopes = useScopes();
  const navigate = useNavigate();
  const validators = useValidators();
  const server = useServerError();
  const reset = useMutation(AuthService.method.resetPassword);

  const form = useAppForm({
    defaultValues: { password: "" },
    validationLogic,
    onSubmit: async ({ value }) => {
      await server.run(async () => {
        await reset.mutateAsync({ token, password: value.password });
        scopes.reset();
        await navigate(homePath(scope), { replace: true });
      });
    },
  });

  return (
    <form.AppForm>
      <form.Form server={server}>
        <form.FormError />
        {errorDetail(reset.error)?.reason === ErrorReason.INVITE_INVALID && (
          <p className="text-sm">{t("reset.invalidHelp")}</p>
        )}
        <form.AppField name="password" validators={{ onDynamic: validators.newPassword }}>
          {(field) => (
            <field.PasswordField
              label={t("fields.newPassword")}
              help={t("fields.passwordHelp")}
              autoComplete="new-password"
              required
            />
          )}
        </form.AppField>
        <form.SubmitButton className="w-full">{t("reset.submit")}</form.SubmitButton>
      </form.Form>
    </form.AppForm>
  );
}

function Reset() {
  const { t } = useTranslation();
  const scope = useScope();
  const token = useLinkToken();

  return (
    <PageFrame home={scope.deployment ? "/" : homePath(scope)}>
      {token ? (
        <div className="space-y-6">
          <PageHeading title={t("reset.title")}>{t("reset.lead")}</PageHeading>
          {!scope.deployment && (
            <p className="text-sm text-muted-foreground">{t("reset.provider")}</p>
          )}
          <ResetForm key={token} token={token} />
        </div>
      ) : (
        <LinkMissing />
      )}
    </PageFrame>
  );
}

export function TenantResetPage() {
  return <Reset />;
}

export function AdminResetPage() {
  return (
    <ScopeProvider deployment>
      <Reset />
    </ScopeProvider>
  );
}
