import { createFormHook, revalidateLogic } from "@tanstack/react-form";
import { fieldContext, formContext } from "./context";
import {
  CheckboxField,
  PasswordField,
  SelectField,
  SubmitButton,
  TextareaField,
  TextField,
} from "./fields";
import { Form, FormError } from "./form";

export { useServerError } from "./server-error";
export { useValidators } from "./validators";

export const { useAppForm } = createFormHook({
  fieldContext,
  formContext,
  fieldComponents: { TextField, PasswordField, SelectField, TextareaField, CheckboxField },
  formComponents: { Form, FormError, SubmitButton },
});

/** Errors show after the first submit, and then follow each change. */
export const validationLogic = revalidateLogic();
