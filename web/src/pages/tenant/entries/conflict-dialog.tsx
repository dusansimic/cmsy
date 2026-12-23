import { format } from "date-fns";
import type { JsonValue } from "@bufbuild/protobuf";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import type { EntrySummary } from "@/gen/cmsy/v1/entries_pb";
import type { Asset } from "@/gen/cmsy/v1/media_pb";
import type { Field } from "@/gen/cmsy/v1/schema_pb";
import { formatDateTime } from "@/lib/format";
import { AssetThumb } from "../media/asset-thumb";
import { useEntryTitle } from "./entry-status";
import { shortId } from "./model";
import { RichTextView } from "./rich-text-view";
import type { Conflict } from "./values";

/** Names one question: a new saved version is a new question. */
export const choiceKey = ({ locale, field, theirs }: Conflict) =>
  JSON.stringify([locale, field, theirs ?? null]);

interface Lookup {
  fields: Field[];
  related: Record<string, EntrySummary>;
  assets: Record<string, Asset>;
  localeName: (code: string) => string;
}

/** A value as the user knows it from the form. */
function ValueView({
  field,
  value,
  related,
  assets,
}: { field: Field; value: JsonValue } & Pick<Lookup, "related" | "assets">) {
  const { t } = useTranslation();
  const entryTitle = useEntryTitle();
  const { settings } = field;

  if (value === null) {
    return <em>{t("conflict.empty")}</em>;
  }
  if (typeof value === "boolean") {
    return value ? t("entry.yes") : t("entry.no");
  }
  if (settings.case === "richText") {
    return <RichTextView value={value} />;
  }
  const items = Array.isArray(value) ? value : [value];
  if (settings.case === "media") {
    return (
      <span className="block space-y-1">
        {items.map((item) => {
          const id = typeof item === "string" ? item : "";
          const asset = assets[id];
          return (
            <span key={id} className="flex items-center gap-2">
              {asset && (
                <AssetThumb
                  asset={asset}
                  sizes="40px"
                  className="size-10 shrink-0 rounded-md bg-muted object-contain"
                />
              )}
              <span className="min-w-0">
                {asset?.fileName ?? t("media.unknownAsset", { id: shortId(id) })}
              </span>
            </span>
          );
        })}
      </span>
    );
  }
  const text = items.map((item) => {
    const raw = typeof item === "string" ? item : JSON.stringify(item);
    if (settings.case === "select") {
      return settings.value.options.find((option) => option.value === raw)?.label ?? raw;
    }
    if (settings.case === "relation") {
      const summary = related[raw];
      return summary ? entryTitle(summary) : t("entry.unknownEntry", { id: shortId(raw) });
    }
    if (settings.case === "dateTime") {
      return formatDateTime(new Date(raw));
    }
    // Without a time, so that the time zone does not move the day.
    return settings.case === "date" ? format(new Date(`${raw}T00:00:00`), "PP") : raw;
  });
  return <span className="whitespace-pre-wrap">{text.join(", ")}</span>;
}

function Side({
  conflict,
  value,
  lookup,
}: {
  conflict: Conflict;
  value: JsonValue | undefined;
  lookup: Lookup;
}) {
  const { t } = useTranslation();
  const { fields, related, assets } = lookup;

  if (conflict.field) {
    const field = fields.find((item) => item.id === conflict.field);
    return field ? (
      <ValueView field={field} value={value ?? null} related={related} assets={assets} />
    ) : null;
  }
  if (value === undefined) {
    return <em>{t("conflict.removed")}</em>;
  }
  const values = typeof value === "object" && value !== null && !Array.isArray(value) ? value : {};
  return (
    <dl className="space-y-1">
      {fields
        .filter((field) => values[field.id] !== undefined)
        .map((field) => (
          <div key={field.id}>
            <dt className="text-muted-foreground">{field.label}</dt>
            <dd>
              <ValueView
                field={field}
                value={values[field.id]!}
                related={related}
                assets={assets}
              />
            </dd>
          </div>
        ))}
    </dl>
  );
}

interface Props extends Lookup {
  conflicts: Conflict[];
  /** The conflicts that take the saved version. The others keep the user's. */
  onResolve: (theirs: Conflict[]) => void;
  onClose: () => void;
}

/** Shows both versions of each value that two users changed. */
export function ConflictDialog({ conflicts, onResolve, onClose, ...lookup }: Props) {
  const { t } = useTranslation();
  const id = useId();
  const [choices, setChoices] = useState<Record<string, "mine" | "theirs">>({});
  const [missing, setMissing] = useState(false);
  const name = ({ locale, field }: Conflict) => {
    const label = lookup.fields.find((item) => item.id === field)?.label;
    if (!field) {
      return t("conflict.translation", { language: lookup.localeName(locale) });
    }
    return locale ? `${label} (${lookup.localeName(locale)})` : (label ?? "");
  };

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        showCloseButton={false}
        className="max-h-[calc(100svh-2rem)] overflow-y-auto sm:max-w-2xl"
      >
        <DialogHeader>
          <DialogTitle>{t("conflict.title")}</DialogTitle>
          <DialogDescription>{t("conflict.text")}</DialogDescription>
        </DialogHeader>
        {conflicts.map((conflict) => (
          <fieldset key={choiceKey(conflict)} className="min-w-0 space-y-2">
            <legend className="mb-2 text-sm font-medium wrap-anywhere">{name(conflict)}</legend>
            <div className="grid gap-2 sm:grid-cols-2">
              {(["mine", "theirs"] as const).map((side) => (
                <label
                  key={side}
                  className="flex min-w-0 cursor-pointer items-start gap-2 rounded-lg border p-2 text-sm has-checked:border-foreground has-checked:bg-muted"
                >
                  <input
                    type="radio"
                    name={`${id}-${choiceKey(conflict)}`}
                    className="mt-0.5 size-4 shrink-0 accent-primary"
                    checked={choices[choiceKey(conflict)] === side}
                    onChange={() => {
                      setChoices({ ...choices, [choiceKey(conflict)]: side });
                      setMissing(false);
                    }}
                  />
                  <div className="min-w-0 space-y-1 wrap-anywhere">
                    <span className="block font-medium">{t(`conflict.${side}`)}</span>
                    <Side conflict={conflict} value={conflict[side]} lookup={lookup} />
                  </div>
                </label>
              ))}
            </div>
          </fieldset>
        ))}
        {missing && (
          <p role="alert" className="text-sm text-destructive">
            {t("conflict.choose")}
          </p>
        )}
        <div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap sm:justify-end">
          <Button variant="ghost" onClick={onClose}>
            {t("conflict.later")}
          </Button>
          <Button variant="outline" onClick={() => onResolve([])}>
            {t("conflict.allMine")}
          </Button>
          <Button variant="outline" onClick={() => onResolve(conflicts)}>
            {t("conflict.allTheirs")}
          </Button>
          <Button
            onClick={() => {
              if (conflicts.some((conflict) => !choices[choiceKey(conflict)])) {
                setMissing(true);
                return;
              }
              onResolve(conflicts.filter((conflict) => choices[choiceKey(conflict)] === "theirs"));
            }}
          >
            {t("conflict.save")}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
