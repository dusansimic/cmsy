import { useRef } from "react";
import { useTranslation } from "react-i18next";
import { useErrorText } from "@/api/use-error-text";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

export function Loading() {
  const { t } = useTranslation();

  return (
    // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- <output> cannot contain blocks.
    <div role="status" className="space-y-3">
      <span className="sr-only">{t("common.loading")}</span>
      <Skeleton className="h-6 w-2/3" />
      <Skeleton className="h-5 w-full" />
      <Skeleton className="h-5 w-5/6" />
    </div>
  );
}

export function LoadError({ error, onRetry }: { error: unknown; onRetry: () => unknown }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const region = useRef<HTMLDivElement>(null);

  return (
    <div ref={region} tabIndex={-1} className="space-y-3 rounded-sm">
      <Alert variant="destructive">
        <AlertTitle>{t("common.loadError")}</AlertTitle>
        <AlertDescription>{errorText(error)}</AlertDescription>
      </Alert>
      <Button
        variant="outline"
        onClick={() => {
          // The button goes away during the request. Keep the focus at the same place.
          region.current?.focus();
          void onRetry();
        }}
      >
        {t("common.retry")}
      </Button>
    </div>
  );
}

export function EmptyState({ title, text }: { title: string; text?: string }) {
  return (
    <div className="rounded-xl border border-dashed p-6 text-center">
      <p className="font-medium">{title}</p>
      {text && <p className="mt-1 text-sm text-muted-foreground">{text}</p>}
    </div>
  );
}
