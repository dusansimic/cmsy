import { useTranslation } from "react-i18next";
import { PageHeading } from "@/components/page-heading";

export function LinkMissing() {
  const { t } = useTranslation();

  return <PageHeading title={t("link.missingTitle")}>{t("link.missingText")}</PageHeading>;
}
