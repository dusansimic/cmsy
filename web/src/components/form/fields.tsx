import { Eye, EyeOff } from "lucide-react";
import { type ComponentProps, type ReactNode, useContext, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { BusyIcon } from "@/components/busy-icon";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Textarea } from "@/components/ui/textarea";
import { useFieldContext, useFormContext } from "./context";
import { ServerErrorContext } from "./server-error";

interface FieldProps {
  label: string;
  help?: ReactNode;
}

/** The parts that connect a control with its label, help and error. */
function useControl(help: ReactNode) {
  const field = useFieldContext<unknown>();
  const server = useContext(ServerErrorContext);
  const id = useId();
  const serverMessage = server.error?.field === field.name ? server.error.message : undefined;
  const first: unknown = field.state.meta.errors[0];
  const message = serverMessage ?? (typeof first === "string" ? first : undefined);
  const describedBy = [help ? `${id}-help` : "", message ? `${id}-error` : ""]
    .filter(Boolean)
    .join(" ");

  return {
    id,
    message,
    changed: () => server.clear(field.name),
    control: {
      id,
      name: field.name,
      onBlur: field.handleBlur,
      "aria-invalid": message ? true : undefined,
      "aria-describedby": describedBy || undefined,
    },
  };
}

function Shell({
  id,
  label,
  help,
  message,
  children,
}: FieldProps & { id: string; message: string | undefined; children: ReactNode }) {
  return (
    <Field data-invalid={message ? true : undefined}>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      {children}
      {help && <FieldDescription id={`${id}-help`}>{help}</FieldDescription>}
      {message && <FieldError id={`${id}-error`}>{message}</FieldError>}
    </Field>
  );
}

type InputProps = Omit<ComponentProps<"input">, "id" | "name" | "value" | "onChange" | "onBlur">;

export function TextField({ label, help, ...props }: FieldProps & InputProps) {
  const field = useFieldContext<string>();
  const { id, message, changed, control } = useControl(help);

  return (
    <Shell id={id} label={label} help={help} message={message}>
      <Input
        {...props}
        {...control}
        value={field.state.value}
        onChange={(event) => {
          changed();
          field.handleChange(event.target.value);
        }}
      />
    </Shell>
  );
}

export function PasswordField({ label, help, ...props }: FieldProps & InputProps) {
  const { t } = useTranslation();
  const field = useFieldContext<string>();
  const { id, message, changed, control } = useControl(help);
  const [visible, setVisible] = useState(false);

  return (
    <Shell id={id} label={label} help={help} message={message}>
      <div className="flex gap-2">
        <Input
          {...props}
          {...control}
          type={visible ? "text" : "password"}
          autoCapitalize="none"
          spellCheck={false}
          value={field.state.value}
          onChange={(event) => {
            changed();
            field.handleChange(event.target.value);
          }}
        />
        <Button
          type="button"
          variant="outline"
          size="icon"
          aria-label={t("fields.showPassword")}
          title={t("fields.showPassword")}
          aria-pressed={visible}
          onClick={() => setVisible(!visible)}
        >
          {visible ? <EyeOff aria-hidden="true" /> : <Eye aria-hidden="true" />}
        </Button>
      </div>
    </Shell>
  );
}

interface Option {
  value: string;
  label: string;
}

export function SelectField({
  label,
  help,
  options,
  disabled,
}: FieldProps & { options: Option[]; disabled?: boolean }) {
  const field = useFieldContext<string>();
  const { id, message, changed, control } = useControl(help);

  return (
    <Shell id={id} label={label} help={help} message={message}>
      <NativeSelect
        {...control}
        disabled={disabled}
        className="w-full"
        value={field.state.value}
        onChange={(event) => {
          changed();
          field.handleChange(event.target.value);
        }}
      >
        {options.map((option) => (
          <NativeSelectOption key={option.value} value={option.value}>
            {option.label}
          </NativeSelectOption>
        ))}
      </NativeSelect>
    </Shell>
  );
}

export function TextareaField({ label, help }: FieldProps) {
  const field = useFieldContext<string>();
  const { id, message, changed, control } = useControl(help);

  return (
    <Shell id={id} label={label} help={help} message={message}>
      <Textarea
        {...control}
        autoCapitalize="none"
        spellCheck={false}
        value={field.state.value}
        onChange={(event) => {
          changed();
          field.handleChange(event.target.value);
        }}
      />
    </Shell>
  );
}

export function CheckboxField({ label, help, disabled }: FieldProps & { disabled?: boolean }) {
  const field = useFieldContext<boolean>();
  const { id, message, changed, control } = useControl(help);

  return (
    <div className="space-y-1">
      <div className="flex items-start gap-2">
        <input
          {...control}
          type="checkbox"
          disabled={disabled}
          className="mt-0.5 size-4 shrink-0 accent-primary"
          checked={field.state.value}
          onChange={(event) => {
            changed();
            field.handleChange(event.target.checked);
          }}
        />
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
      </div>
      {help && (
        <FieldDescription id={`${id}-help`} className="pl-6">
          {help}
        </FieldDescription>
      )}
      {message && <FieldError id={`${id}-error`}>{message}</FieldError>}
    </div>
  );
}

export function SubmitButton({ children, ...props }: ComponentProps<typeof Button>) {
  const form = useFormContext();

  return (
    <form.Subscribe selector={(state) => state.isSubmitting}>
      {(busy) => (
        // The button keeps the focus while the request runs.
        <Button {...props} type="submit" disabled={busy} focusableWhenDisabled>
          {busy && <BusyIcon />}
          {children}
        </Button>
      )}
    </form.Subscribe>
  );
}
