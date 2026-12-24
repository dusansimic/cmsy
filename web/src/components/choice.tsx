import { type ComponentProps, useId } from "react";
import { FieldLabel } from "@/components/ui/field";

/** One radio button or checkbox with a short explanation. */
export function Choice({
  label,
  help,
  ...props
}: { label: string; help: string } & Omit<ComponentProps<"input">, "id">) {
  const id = useId();

  return (
    <div className="flex items-start gap-2">
      <input
        {...props}
        id={id}
        aria-describedby={`${id}-help`}
        className="mt-0.5 size-4 shrink-0 accent-primary"
      />
      <div className="space-y-0.5">
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
        <p id={`${id}-help`} className="text-sm text-muted-foreground">
          {help}
        </p>
      </div>
    </div>
  );
}
