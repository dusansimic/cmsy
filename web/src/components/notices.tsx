import { X } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { useNoticeStore } from "@/stores/notices";

/** Shows the result of an action, and announces it to screen readers. */
export function Notices() {
  const { t } = useTranslation();
  const message = useNoticeStore((state) => state.message);
  const id = useNoticeStore((state) => state.id);
  const clear = useNoticeStore((state) => state.clear);

  return (
    // This element stays in the page, so that screen readers announce its changes.
    <div
      aria-live="polite"
      aria-atomic="true"
      className="pointer-events-none fixed inset-x-0 bottom-0 z-60 flex justify-center p-4"
    >
      {message && (
        <div
          key={id}
          className="pointer-events-auto flex max-w-md items-center gap-2 rounded-lg bg-primary py-2 pr-2 pl-4 text-sm text-primary-foreground shadow-lg"
        >
          <p className="min-w-0 wrap-break-word">{message}</p>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={t("common.dismiss")}
            className="hover:bg-primary-foreground/15 hover:text-primary-foreground dark:hover:bg-primary-foreground/15"
            onClick={clear}
          >
            <X aria-hidden="true" />
          </Button>
        </div>
      )}
    </div>
  );
}
