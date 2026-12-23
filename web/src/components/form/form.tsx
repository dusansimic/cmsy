import { cn } from "cn";
import { type FormEvent, type ReactNode, useContext, useRef } from "react";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { useFormContext } from "./context";
import { ServerErrorContext, type ServerError } from "./server-error";

interface Props {
  server: ServerError;
  className?: string;
  children: ReactNode;
}

export function Form({ server, className, children }: Props) {
  const form = useFormContext();
  const element = useRef<HTMLFormElement>(null);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    // A form in a dialog must not submit a form around it.
    event.stopPropagation();
    if (form.state.isSubmitting) {
      return;
    }
    server.clear();
    await form.handleSubmit();
    requestAnimationFrame(() =>
      element.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus(),
    );
  };

  return (
    <ServerErrorContext.Provider value={server}>
      <form
        ref={element}
        noValidate
        className={cn("space-y-5", className)}
        onSubmit={(event) => void submit(event)}
      >
        {children}
      </form>
    </ServerErrorContext.Provider>
  );
}

/** An error of the server that does not belong to one field. */
export function FormError() {
  const form = useFormContext();
  const { error } = useContext(ServerErrorContext);

  if (!error || (error.field && error.field in (form.state.values as object))) {
    return null;
  }
  return (
    <Alert variant="destructive">
      <AlertDescription>{error.message}</AlertDescription>
    </Alert>
  );
}
