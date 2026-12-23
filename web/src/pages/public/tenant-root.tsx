import { useQuery } from "@connectrpc/connect-query";
import { useTranslation } from "react-i18next";
import { Link, Outlet, useParams } from "react-router";
import { isNotFound } from "@/api/errors";
import { useScope } from "@/api/scope-context";
import { ScopeProvider } from "@/api/scope-provider";
import { PageFrame } from "@/components/page-frame";
import { PageHeading } from "@/components/page-heading";
import { LoadError, Loading } from "@/components/query-state";
import { buttonVariants } from "@/components/ui/button";
import { AuthService } from "@/gen/cmsy/v1/auth_pb";
import { slugPattern } from "@/lib/paths";
import { TenantContext } from "./tenant-context";

function UnknownTenant() {
  const { t } = useTranslation();

  return (
    <PageFrame>
      <div className="space-y-6">
        <PageHeading title={t("unknownTenant.title")}>{t("unknownTenant.text")}</PageHeading>
        <Link to="/" className={buttonVariants()}>
          {t("backHome")}
        </Link>
      </div>
    </PageFrame>
  );
}

/** Reads the tenant before it shows a page of the tenant. */
function TenantGate() {
  const { tenant } = useScope();
  const page = useQuery(AuthService.method.getLoginPage, {}, { meta: { public: true } });

  if (page.data) {
    return (
      <TenantContext.Provider key={tenant} value={page.data}>
        <Outlet />
      </TenantContext.Provider>
    );
  }
  if (isNotFound(page.error)) {
    return <UnknownTenant />;
  }
  return (
    <PageFrame>
      {page.isError ? <LoadError error={page.error} onRetry={page.refetch} /> : <Loading />}
    </PageFrame>
  );
}

/** The route of /t/:slug. */
export function TenantRoot() {
  const { slug = "" } = useParams();

  if (slug.length > 63 || !slugPattern.test(slug)) {
    return <UnknownTenant />;
  }
  return (
    <ScopeProvider tenant={slug}>
      <TenantGate />
    </ScopeProvider>
  );
}
