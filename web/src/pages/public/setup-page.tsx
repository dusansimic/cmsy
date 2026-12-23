import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import { useScopes } from "@/api/scope-context";
import { ScopeProvider } from "@/api/scope-provider";
import { useAppForm, useServerError, useValidators, validationLogic } from "@/components/form";
import { PageFrame } from "@/components/page-frame";
import { PageHeading } from "@/components/page-heading";
import { LoadError, Loading } from "@/components/query-state";
import { buttonVariants } from "@/components/ui/button";
import { SetupService } from "@/gen/cmsy/v1/auth_pb";
import { useLinkToken } from "@/lib/use-link-token";

function SetupForm({ token }: { token: string }) {
  const { t } = useTranslation();
  const scopes = useScopes();
  const navigate = useNavigate();
  const validators = useValidators();
  const server = useServerError();
  const setup = useMutation(SetupService.method.completeSetup);

  const form = useAppForm({
    defaultValues: { email: "", name: "", password: "" },
    validationLogic,
    onSubmit: async ({ value }) => {
      await server.run(async () => {
        await setup.mutateAsync({ ...value, email: value.email.trim(), token });
        scopes.reset();
        await navigate("/admin", { replace: true });
      });
    },
  });

  return (
    <form.AppForm>
      <form.Form server={server}>
        <form.FormError />
        <form.AppField name="name" validators={{ onDynamic: validators.text(200) }}>
          {(field) => <field.TextField label={t("fields.name")} autoComplete="name" required />}
        </form.AppField>
        <form.AppField name="email" validators={{ onDynamic: validators.email }}>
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
        <form.AppField name="password" validators={{ onDynamic: validators.newPassword }}>
          {(field) => (
            <field.PasswordField
              label={t("fields.password")}
              help={t("fields.passwordHelp")}
              autoComplete="new-password"
              required
            />
          )}
        </form.AppField>
        <form.SubmitButton className="w-full">{t("setup.submit")}</form.SubmitButton>
      </form.Form>
    </form.AppForm>
  );
}

function Setup() {
  const { t } = useTranslation();
  const token = useLinkToken();
  const state = useQuery(SetupService.method.getSetupState, {}, { meta: { public: true } });

  if (!state.data) {
    return state.isError ? <LoadError error={state.error} onRetry={state.refetch} /> : <Loading />;
  }
  if (!state.data.setupRequired) {
    return (
      <div className="space-y-6">
        <PageHeading title={t("setup.doneTitle")}>{t("setup.doneText")}</PageHeading>
        <Link to="/admin/login" className={buttonVariants()}>
          {t("start.adminLink")}
        </Link>
      </div>
    );
  }
  if (!token) {
    return <PageHeading title={t("setup.linkTitle")}>{t("setup.linkText")}</PageHeading>;
  }
  return (
    <div className="space-y-6">
      <PageHeading title={t("setup.title")}>{t("setup.lead")}</PageHeading>
      <SetupForm token={token} />
    </div>
  );
}

export function SetupPage() {
  return (
    <ScopeProvider deployment>
      <PageFrame>
        <Setup />
      </PageFrame>
    </ScopeProvider>
  );
}
