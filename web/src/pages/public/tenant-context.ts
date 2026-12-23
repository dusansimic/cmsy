import { createContext, useContext } from "react";
import type { GetLoginPageResponse } from "@/gen/cmsy/v1/auth_pb";

export const TenantContext = createContext<GetLoginPageResponse | null>(null);

/** The public facts of the tenant of the address. It is null on admin pages. */
export function useTenant(): GetLoginPageResponse | null {
  return useContext(TenantContext);
}
