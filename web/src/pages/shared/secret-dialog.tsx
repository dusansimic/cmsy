import { useState } from "react";
import { useTranslation } from "react-i18next";
import { CopyField } from "@/components/copy-field";
import { ModalDialog, type ReturnFocus } from "@/components/dialogs";
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";

interface Props {
  title: string;
  description: string;
  label: string;
  secret: string;
  /** A second text that has the secret, such as a command. */
  example?: { label: string; value: string };
  warning?: string;
  onClose: () => void;
  returnFocus: ReturnFocus;
}

/**
 * Shows a secret that the server gives only one time. It asks before it closes
 * if the user did not copy the secret.
 */
export function SecretDialog({
  title,
  description,
  label,
  secret,
  example,
  warning,
  onClose,
  returnFocus,
}: Props) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);
  const [asking, setAsking] = useState(false);
  const close = () => (copied ? onClose() : setAsking(true));
  const onCopied = () => setCopied(true);

  return (
    <ModalDialog title={title} description={description} onClose={close} returnFocus={returnFocus}>
      {/* A long secret must not make the dialog wider than the screen. */}
      <div className="min-w-0 space-y-4">
        {warning && <p className="font-medium">{warning}</p>}
        <CopyField label={label} value={secret} onCopied={onCopied} />
        {example && <CopyField label={example.label} value={example.value} onCopied={onCopied} />}
        <div className="flex justify-end">
          <Button onClick={close}>{t("common.done")}</Button>
        </div>
      </div>
      <AlertDialog open={asking} onOpenChange={setAsking}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("secretDialog.askTitle")}</AlertDialogTitle>
            <AlertDialogDescription>{t("secretDialog.askText")}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("secretDialog.back")}</AlertDialogCancel>
            <Button variant="destructive" onClick={onClose}>
              {t("secretDialog.close")}
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </ModalDialog>
  );
}
