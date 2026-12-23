import { useTranslation } from "react-i18next";
import { PageFrame } from "@/components/page-frame";
import { PageHeading } from "@/components/page-heading";
import { Button, buttonVariants } from "@/components/ui/button";

export function RouteError() {
  const { t } = useTranslation();

  return (
    <PageFrame>
      <div className="space-y-6">
        <PageHeading title={t("routeError.title")}>{t("routeError.text")}</PageHeading>
        <div className="flex flex-wrap gap-2">
          <Button onClick={() => window.location.reload()}>{t("routeError.reload")}</Button>
          {/* A full page load, because the state of the app can be broken. */}
          <a href="/" className={buttonVariants({ variant: "outline" })}>
            {t("backHome")}
          </a>
        </div>
      </div>
    </PageFrame>
  );
}
