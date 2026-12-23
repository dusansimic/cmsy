import { useTranslation } from "react-i18next";
import { Role, UserStatus } from "@/gen/cmsy/v1/types_pb";

const roles: Partial<Record<number, "writer" | "editor" | "admin" | "deploymentAdmin">> = {
  [Role.WRITER]: "writer",
  [Role.EDITOR]: "editor",
  [Role.ADMIN]: "admin",
  [Role.DEPLOYMENT_ADMIN]: "deploymentAdmin",
};

const tenantRoles = [Role.WRITER, Role.EDITOR, Role.ADMIN] as const;

/** The role of the value of a role option. */
export const toRole = (value: string): Role =>
  tenantRoles.find((role) => String(role) === value) ?? Role.WRITER;

const statuses: Partial<Record<number, "pending" | "active" | "disabled" | "rejected">> = {
  [UserStatus.PENDING]: "pending",
  [UserStatus.ACTIVE]: "active",
  [UserStatus.DISABLED]: "disabled",
  [UserStatus.REJECTED]: "rejected",
};

export function useLabels() {
  const { t } = useTranslation();

  return {
    role: (role: Role) => t(`roles.${roles[role] ?? "unknown"}`),
    status: (status: UserStatus) => t(`status.${statuses[status] ?? "unknown"}`),
    /** The roles that a tenant user can have. */
    roleOptions: tenantRoles.map((role) => ({
      value: String(role),
      label: t(`roles.${roles[role] ?? "unknown"}`),
    })),
  };
}
