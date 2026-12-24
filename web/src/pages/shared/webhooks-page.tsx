import { useTranslation } from "react-i18next";
import { PageHeading } from "@/components/page-heading";
import { WebhooksView } from "./webhooks-view";

export { DeliveriesView as DeliveriesPage } from "./deliveries-view";

export function WebhooksPage() {
  const { t } = useTranslation();

  return (
    <div className="space-y-6">
      <PageHeading title={t("webhooks.title")}>{t("webhooks.lead")}</PageHeading>
      <WebhooksView />
    </div>
  );
}
