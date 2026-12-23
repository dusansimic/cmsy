/** The controls above and below a list with filters. */
import { useEffect, useEffectEvent, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";

const searchDelayMs = 300;

/** The search box. It gives the text after a short wait. */
export function Search({
  label,
  value,
  onSearch,
}: {
  label: string;
  value: string;
  onSearch: (value: string) => void;
}) {
  const id = useId();
  const [state, setState] = useState({ text: value, address: value });
  // The address changed by itself, for example with Back.
  if (state.address !== value) {
    setState({ text: state.text.trim() === value ? state.text : value, address: value });
  }
  const { text } = state;
  const search = useEffectEvent(onSearch);

  useEffect(() => {
    if (text.trim() === value) {
      return undefined;
    }
    const timer = setTimeout(() => search(text.trim()), searchDelayMs);
    return () => clearTimeout(timer);
  }, [text, value]);

  return (
    <div className="min-w-48 flex-1 space-y-1">
      <Label htmlFor={id}>{label}</Label>
      <Input
        id={id}
        type="search"
        maxLength={200}
        value={text}
        onChange={(event) => setState({ ...state, text: event.target.value })}
      />
    </div>
  );
}

export function Filter({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: string;
  options: [string, string][];
  onChange: (value: string) => void;
}) {
  const id = useId();

  return (
    <div className="space-y-1">
      <Label htmlFor={id}>{label}</Label>
      <NativeSelect id={id} value={value} onChange={(event) => onChange(event.target.value)}>
        {options.map(([option, text]) => (
          <NativeSelectOption key={option} value={option}>
            {text}
          </NativeSelectOption>
        ))}
      </NativeSelect>
    </div>
  );
}

/** The buttons for the pages of a list. It shows nothing if there is one page. */
export function Pager({
  previous,
  next,
  busy,
  onPrevious,
  onNext,
}: {
  /** False on the first page. */
  previous: boolean;
  /** False on the last page. */
  next: boolean;
  /** True while the page is not the one in the address. */
  busy: boolean;
  onPrevious: () => void;
  onNext: () => void;
}) {
  const { t } = useTranslation();

  if (!previous && !next) {
    return null;
  }
  return (
    <nav aria-label={t("entries.pages")} className="flex gap-2">
      <Button
        type="button"
        variant="outline"
        disabled={!previous}
        focusableWhenDisabled
        onClick={onPrevious}
      >
        {t("entries.previous")}
      </Button>
      <Button
        type="button"
        variant="outline"
        disabled={!next || busy}
        focusableWhenDisabled
        onClick={onNext}
      >
        {t("entries.next")}
      </Button>
    </nav>
  );
}
