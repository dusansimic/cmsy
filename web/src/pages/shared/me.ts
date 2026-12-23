import { createContext, useContext } from "react";
import type { GetMeResponse } from "@/gen/cmsy/v1/profile_pb";

export const MeContext = createContext<GetMeResponse | null>(null);

/** The signed-in account. Only for pages inside AccountLayout. */
export function useMe(): GetMeResponse {
  const me = useContext(MeContext);
  if (!me) {
    throw new Error("MeContext is missing");
  }
  return me;
}
