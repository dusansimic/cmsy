import { useTranslation } from "react-i18next";
import { PageFrame } from "@/components/page-frame";
import { PageHeading } from "@/components/page-heading";

/**
 * The page in the window of the test login. It calls nothing: the first window
 * reads the result.
 */
export function ProviderTestPage() {
  const { t } = useTranslation();

  return (
    <PageFrame>
      <PageHeading title={t("providerTest.title")}>{t("providerTest.text")}</PageHeading>
    </PageFrame>
  );
}
