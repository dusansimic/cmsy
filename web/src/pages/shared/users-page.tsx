import { useTranslation } from "react-i18next";
import { PageHeading } from "@/components/page-heading";
import { UsersView } from "./users-view";

export function UsersPage() {
  const { t } = useTranslation();

  return (
    <div className="space-y-6">
      <PageHeading title={t("users.title")} />
      <UsersView />
    </div>
  );
}
