import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { PageFrame } from "@/components/page-frame";
import { PageHeading } from "@/components/page-heading";
import { buttonVariants } from "@/components/ui/button";

export function NotFoundPage() {
  const { t } = useTranslation();

  return (
    <PageFrame>
      <div className="space-y-6">
        <PageHeading title={t("notFound.title")}>{t("notFound.text")}</PageHeading>
        <Link to="/" className={buttonVariants()}>
          {t("backHome")}
        </Link>
      </div>
    </PageFrame>
  );
}
