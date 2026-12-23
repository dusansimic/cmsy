import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { useScope } from "@/api/scope-context";
import { PageFrame } from "@/components/page-frame";
import { PageHeading } from "@/components/page-heading";
import { buttonVariants } from "@/components/ui/button";
import { homePath, loginPath } from "@/lib/paths";
import { useTenant } from "./tenant-context";

export function WaitingPage() {
  const { t } = useTranslation();
  const scope = useScope();
  const tenant = useTenant();

  return (
    <PageFrame home={homePath(scope)}>
      <div className="space-y-6">
        <PageHeading title={t("waiting.title")}>
          {t("waiting.text", { tenant: tenant?.tenantName ?? "" })}
        </PageHeading>
        <Link to={loginPath(scope)} className={buttonVariants({ variant: "outline" })}>
          {t("waiting.back")}
        </Link>
      </div>
    </PageFrame>
  );
}
