import { useState } from "react";
import { useTranslation } from "react-i18next";
import { BusyIcon } from "@/components/busy-icon";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";

/** Somebody else changed the type. The user must load it again. */
export function SchemaChanged({ onReload }: { onReload: () => Promise<unknown> }) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState(false);

  return (
    <div className="space-y-3">
      <Alert variant="destructive">
        <AlertTitle>{t("errors.reason.SCHEMA_CHANGED")}</AlertTitle>
        <AlertDescription>{t("review.reloadText")}</AlertDescription>
      </Alert>
      <Button
        type="button"
        variant="outline"
        disabled={busy}
        focusableWhenDisabled
        onClick={() => {
          setBusy(true);
          void onReload().finally(() => setBusy(false));
        }}
      >
        {busy && <BusyIcon />}
        {t("review.reload")}
      </Button>
    </div>
  );
}
