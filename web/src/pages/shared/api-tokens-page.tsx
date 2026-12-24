import { useTranslation } from "react-i18next";
import { PageHeading } from "@/components/page-heading";
import { ApiTokensView } from "./api-tokens-view";

export function ApiTokensPage() {
  const { t } = useTranslation();

  return (
    <div className="space-y-6">
      <PageHeading title={t("apiTokens.title")}>{t("apiTokens.lead")}</PageHeading>
      <ApiTokensView />
    </div>
  );
}
