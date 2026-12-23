import { useTranslation } from "react-i18next";
import { PageHeading } from "@/components/page-heading";
import { useLabels } from "@/lib/labels";
import { useMe } from "../shared/me";

export function WelcomePage() {
  const { t } = useTranslation();
  const labels = useLabels();
  const { user, tenant } = useMe();

  return (
    <div className="space-y-4">
      <PageHeading title={t("welcome.title", { name: user?.name || user?.email || "" })}>
        {user && t("welcome.role", { tenant: tenant?.name ?? "", role: labels.role(user.role) })}
      </PageHeading>
      <p className="text-muted-foreground">{t("welcome.soon")}</p>
    </div>
  );
}
