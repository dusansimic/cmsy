import { useId, useRef } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useNoticeStore } from "@/stores/notices";

interface Props {
  label: string;
  value: string;
  help?: string;
  /** Runs after the user copied the value, also with the keys of the browser. */
  onCopied?: () => void;
}

/** A text that the user copies, such as a link that is shown one time. */
export function CopyField({ label, value, help, onCopied }: Props) {
  const { t } = useTranslation();
  const show = useNoticeStore((state) => state.show);
  const id = useId();
  const input = useRef<HTMLInputElement>(null);

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      show(t("common.copied"));
      onCopied?.();
    } catch {
      // The clipboard works only over https or on localhost.
      input.current?.select();
      show(t("common.copyFailed"));
    }
  };

  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      <div className="flex gap-2">
        <Input
          id={id}
          ref={input}
          readOnly
          value={value}
          aria-describedby={help ? `${id}-help` : undefined}
          onFocus={(event) => event.target.select()}
          onCopy={onCopied}
          className="font-mono"
        />
        <Button type="button" variant="outline" onClick={() => void copy()}>
          {t("common.copy")}
        </Button>
      </div>
      {help && (
        <p id={`${id}-help`} className="text-sm text-muted-foreground">
          {help}
        </p>
      )}
    </div>
  );
}
