import { useMutation } from "@connectrpc/connect-query";
import { type FormEvent, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { errorDetail } from "@/api/errors";
import { useErrorText } from "@/api/use-error-text";
import { BusyIcon } from "@/components/busy-icon";
import { DialogButtons, ModalDialog, type ReturnFocus } from "@/components/dialogs";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import {
  ChangeProblemKind,
  type ChangeProblem,
  type ChangePlan,
  type ContentType,
  ContentTypeKind,
  SchemaService,
  type TypeChange,
} from "@/gen/cmsy/v1/schema_pb";
import { SchemaChanged } from "./schema-changed";
import { stepText } from "./step-text";

function Problem({ problem }: { problem: ChangeProblem }) {
  const { t } = useTranslation();
  const values = { field: problem.fieldName, count: Number(problem.entryCount) };
  const rest = Number(problem.entryCount) - problem.entries.length;

  return (
    <Alert variant="destructive">
      <AlertTitle className="wrap-anywhere">
        {problem.kind === ChangeProblemKind.DUPLICATE_VALUES
          ? t("review.duplicateValues", values)
          : t("review.missingValues", values)}
      </AlertTitle>
      <AlertDescription className="wrap-anywhere">
        <ul className="list-disc pl-4">
          {problem.entries.map((entry) => (
            <li key={`${entry.id}/${entry.locale}`}>
              {entry.title || entry.id}
              {entry.locale && ` (${entry.locale})`}
            </li>
          ))}
        </ul>
        {rest > 0 && <p>{t("review.moreEntries", { count: rest })}</p>}
      </AlertDescription>
    </Alert>
  );
}

interface Props {
  change: TypeChange;
  plan: ChangePlan;
  isAdmin: boolean;
  onApplied: (type: ContentType | undefined) => Promise<unknown>;
  /** Loads the saved type again. Undefined for a new type. */
  onReload: (() => Promise<unknown>) | undefined;
  onClose: () => void;
  returnFocus: ReturnFocus;
}

export function ReviewDialog({
  change,
  plan,
  isAdmin,
  onApplied,
  onReload,
  onClose,
  returnFocus,
}: Props) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const id = useId();
  const form = useRef<HTMLFormElement>(null);
  const apply = useMutation(SchemaService.method.applyChange);
  /** What the user typed, by the name of the field. */
  const [typed, setTyped] = useState<Record<string, string>>({});
  const [attempted, setAttempted] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();

  if (plan.steps.length === 0 && plan.problems.length === 0) {
    return (
      <ModalDialog
        title={t("review.title")}
        description={t("review.noChanges")}
        onClose={onClose}
        returnFocus={returnFocus}
      >
        <div className="flex justify-end">
          <Button onClick={onClose}>{t("common.close")}</Button>
        </div>
      </ModalDialog>
    );
  }

  // The first step of a field that deletes data asks for the name of the field.
  const confirmAt = new Map<number, string>();
  plan.steps.forEach((step, index) => {
    if (step.deletesData && ![...confirmAt.values()].includes(step.fieldName)) {
      confirmAt.set(index, step.fieldName);
    }
  });
  const confirmNames = [...confirmAt.values()];
  const adminNeeded = !isAdmin && plan.steps.some((step) => step.needsAdmin);
  const blocked = adminNeeded || plan.problems.length > 0;

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || blocked) {
      return;
    }
    setAttempted(true);
    setError(undefined);
    if (confirmNames.some((name) => typed[name] !== name)) {
      requestAnimationFrame(() =>
        form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus(),
      );
      return;
    }
    setBusy(true);
    try {
      const { type } = await apply.mutateAsync({ change, planHash: plan.hash, confirmNames });
      await onApplied(type);
    } catch (cause) {
      setError(cause);
      setBusy(false);
    }
  };

  const changed = errorDetail(error)?.reason === ErrorReason.SCHEMA_CHANGED;

  return (
    <ModalDialog
      title={t("review.title")}
      description={t("review.lead")}
      onClose={() => !busy && onClose()}
      returnFocus={returnFocus}
    >
      <form ref={form} noValidate className="space-y-4" onSubmit={(e) => void submit(e)}>
        <ul aria-label={t("review.steps")} className="divide-y rounded-lg border">
          {plan.steps.map((step, index) => {
            const name = confirmAt.get(index);
            const wrong = attempted && name !== undefined && typed[name] !== name;
            return (
              // A plan does not change, so the index names its steps.
              <li key={index} className="space-y-2 p-3">
                <p className="wrap-anywhere">
                  {stepText(t, step, change.type?.kind === ContentTypeKind.BLOCK)}
                </p>
                {(step.deletesData || step.needsAdmin) && (
                  <p className="flex flex-wrap gap-1">
                    {step.deletesData && (
                      <Badge variant="destructive">{t("review.deletesData")}</Badge>
                    )}
                    {step.needsAdmin && <Badge variant="outline">{t("review.needsAdmin")}</Badge>}
                  </p>
                )}
                {name !== undefined && !blocked && (
                  <Field data-invalid={wrong ? true : undefined}>
                    <FieldLabel htmlFor={`${id}-${index}`} className="wrap-anywhere">
                      {t("review.confirm", { name })}
                    </FieldLabel>
                    <Input
                      id={`${id}-${index}`}
                      autoComplete="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      className="font-mono"
                      required
                      aria-invalid={wrong ? true : undefined}
                      aria-describedby={wrong ? `${id}-${index}-error` : undefined}
                      value={typed[name] ?? ""}
                      onChange={(event) => setTyped({ ...typed, [name]: event.target.value })}
                    />
                    {wrong && (
                      <FieldError id={`${id}-${index}-error`}>
                        {t("errors.reason.NAME_MISMATCH")}
                      </FieldError>
                    )}
                  </Field>
                )}
              </li>
            );
          })}
        </ul>
        {plan.problems.map((problem) => (
          <Problem key={`${problem.kind}/${problem.fieldName}`} problem={problem} />
        ))}
        {blocked && (
          <p id={`${id}-blocked`} className="font-medium">
            {adminNeeded ? t("review.askAdmin") : t("review.correctEntries")}
          </p>
        )}
        {changed && onReload ? (
          <SchemaChanged onReload={onReload} />
        ) : (
          error !== undefined && (
            <Alert variant="destructive">
              <AlertDescription>{errorText(error)}</AlertDescription>
            </Alert>
          )
        )}
        <DialogButtons onCancel={onClose}>
          <Button
            type="submit"
            className="aria-disabled:opacity-50"
            disabled={blocked || busy}
            focusableWhenDisabled
            aria-describedby={blocked ? `${id}-blocked` : undefined}
          >
            {busy && <BusyIcon />}
            {t("review.apply")}
          </Button>
        </DialogButtons>
      </form>
    </ModalDialog>
  );
}
