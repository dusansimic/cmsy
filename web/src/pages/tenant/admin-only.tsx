import { useTranslation } from "react-i18next";
import { Outlet } from "react-router";
import { PageHeading } from "@/components/page-heading";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { useMe } from "../shared/me";

/**
 * Pages for tenant admins. Another role can type the address, so it gets a clear
 * text and no controls. The server checks the rights of each call.
 */
export function AdminOnly() {
  const { t } = useTranslation();
  const { user } = useMe();

  if (user?.role === Role.ADMIN) {
    return <Outlet />;
  }
  return <PageHeading title={t("adminOnly.title")}>{t("adminOnly.text")}</PageHeading>;
}
