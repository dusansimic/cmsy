import { createContext, useState } from "react";
import { errorDetail, violationField } from "@/api/errors";
import { useErrorText } from "@/api/use-error-text";

export interface ServerError {
  error: { message: string; field?: string } | undefined;
  /** Removes the error. With a field name, only the error of that field. */
  clear: (field?: string) => void;
  /**
   * Runs a call and keeps its error for the form. fields tells at which field
   * an error reason shows.
   */
  run: (call: () => Promise<unknown>, fields?: Partial<Record<number, string>>) => Promise<boolean>;
}

export function useServerError(): ServerError {
  const errorText = useErrorText();
  const [error, setError] = useState<ServerError["error"]>();

  return {
    error,
    clear: (field) =>
      setError((previous) => (field && previous?.field !== field ? previous : undefined)),
    run: async (call, fields = {}) => {
      setError(undefined);
      try {
        await call();
        return true;
      } catch (cause) {
        const reason = errorDetail(cause)?.reason;
        const field = (reason === undefined ? undefined : fields[reason]) ?? violationField(cause);
        setError({ message: errorText(cause), field });
        return false;
      }
    },
  };
}

export const ServerErrorContext = createContext<ServerError>({
  error: undefined,
  clear: () => {},
  run: () => Promise.resolve(false),
});
