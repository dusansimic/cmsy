import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { BusyIcon } from "@/components/busy-icon";
import { useServerError } from "@/components/form";
import { Alert, AlertDescription } from "@/components/ui/alert";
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
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

/** The element that gets the focus when the dialog closes. */
export type ReturnFocus = () => HTMLElement | false | null;

/**
 * Gives the focus back to the button that opened a dialog. If the button is
 * gone, the fallback or the main content gets it.
 */
export function returnFocusTo(element: HTMLElement | null, fallback?: string): ReturnFocus {
  return () =>
    element?.isConnected
      ? element
      : ((fallback ? document.querySelector<HTMLElement>(fallback) : null) ??
        document.getElementById("main"));
}

/**
 * Waits until React shows the new data of an action. Call it before a dialog
 * closes. Else returnFocus still finds a button that goes away right after,
 * such as the button of a deleted row, and the focus goes to the page body.
 * React Query tells its changes in a timer, so one later timer is enough.
 */
export const rendered = () => new Promise<void>((resolve) => setTimeout(resolve));

const contentClass = "max-h-[calc(100svh-2rem)] overflow-y-auto";

interface Props {
  title: string;
  description?: ReactNode;
  onClose: () => void;
  returnFocus?: ReturnFocus;
  /** For a dialog with a grid. */
  wide?: boolean;
  children: ReactNode;
}

/** A dialog that is open while it is in the page. */
export function ModalDialog({ title, description, onClose, returnFocus, wide, children }: Props) {
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        showCloseButton={false}
        finalFocus={returnFocus}
        className={`${contentClass} ${wide ? "grid-cols-[minmax(0,1fr)] sm:max-w-3xl" : "sm:max-w-md"}`}
      >
        <DialogHeader>
          <DialogTitle className="leading-snug wrap-anywhere">{title}</DialogTitle>
          {description && (
            <DialogDescription className="wrap-anywhere">{description}</DialogDescription>
          )}
        </DialogHeader>
        {children}
      </DialogContent>
    </Dialog>
  );
}

interface ConfirmProps {
  title: string;
  description: ReactNode;
  confirmLabel: string;
  onConfirm: () => Promise<unknown>;
  onClose: () => void;
  returnFocus?: ReturnFocus;
  /** False for an action that removes nothing. */
  destructive?: boolean;
}

/** Asks before an action. It closes after the action succeeds. */
export function ConfirmDialog({
  title,
  description,
  confirmLabel,
  onConfirm,
  onClose,
  returnFocus,
  destructive = true,
}: ConfirmProps) {
  const { t } = useTranslation();
  const server = useServerError();
  const [busy, setBusy] = useState(false);

  const confirm = async () => {
    setBusy(true);
    const done = await server.run(onConfirm);
    // Only a removal takes buttons away. Another action can open a dialog, and
    // then this one must close first.
    if (done && destructive) {
      await rendered();
    }
    setBusy(false);
    if (done) {
      onClose();
    }
  };

  return (
    <AlertDialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <AlertDialogContent finalFocus={returnFocus} className={contentClass}>
        <AlertDialogHeader>
          <AlertDialogTitle className="wrap-anywhere">{title}</AlertDialogTitle>
          <AlertDialogDescription className="wrap-anywhere">{description}</AlertDialogDescription>
        </AlertDialogHeader>
        {server.error && (
          <Alert variant="destructive">
            <AlertDescription>{server.error.message}</AlertDescription>
          </Alert>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>{t("common.cancel")}</AlertDialogCancel>
          <Button
            variant={destructive ? "destructive" : "default"}
            disabled={busy}
            focusableWhenDisabled
            onClick={() => void confirm()}
          >
            {busy && <BusyIcon />}
            {confirmLabel}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

/** The buttons under the form of a dialog. */
export function DialogButtons({
  onCancel,
  children,
}: {
  onCancel: () => void;
  children: ReactNode;
}) {
  const { t } = useTranslation();

  return (
    <div className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
      <Button type="button" variant="outline" onClick={onCancel}>
        {t("common.cancel")}
      </Button>
      {children}
    </div>
  );
}
