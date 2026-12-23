import { useTranslation } from "react-i18next";
import { Outlet } from "react-router";
import { PageHeading } from "@/components/page-heading";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { useMe } from "../shared/me";

/**
 * Pages for some roles of a tenant. Another role can type the address, so it
 * gets a clear text and no controls. The server checks the rights of each call.
 */
function RoleOnly({ roles, title, text }: { roles: Role[]; title: string; text: string }) {
  const { user } = useMe();

  if (user && roles.includes(user.role)) {
    return <Outlet />;
  }
  return <PageHeading title={title}>{text}</PageHeading>;
}

export function AdminOnly() {
  const { t } = useTranslation();

  return <RoleOnly roles={[Role.ADMIN]} title={t("adminOnly.title")} text={t("adminOnly.text")} />;
}

export function EditorOnly() {
  const { t } = useTranslation();

  return (
    <RoleOnly
      roles={[Role.EDITOR, Role.ADMIN]}
      title={t("editorOnly.title")}
      text={t("editorOnly.text")}
    />
  );
}
