import { useEffect, useState } from "react";
import { useLocation, useNavigate } from "react-router";

/**
 * The secret of a one-time link. It is in the fragment of the address, so the
 * browser does not send it to a server. This reads it, keeps it only in memory
 * and removes it from the address bar. It is empty after a reload.
 */
export function useLinkToken(): string {
  const { hash, pathname, search } = useLocation();
  const navigate = useNavigate();
  const fragment = hash.slice(1);
  const [token, setToken] = useState(fragment);

  // Another link of the same page was opened.
  if (fragment && fragment !== token) {
    setToken(fragment);
  }

  useEffect(() => {
    if (fragment) {
      // This calls history.replaceState, and the router forgets the fragment too.
      void navigate({ pathname, search }, { replace: true });
    }
  }, [fragment, pathname, search, navigate]);

  return token;
}
