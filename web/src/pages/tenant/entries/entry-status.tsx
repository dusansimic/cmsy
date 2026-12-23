import { useTranslation } from "react-i18next";
import { Badge } from "@/components/ui/badge";
import { type EntryStatus, type EntrySummary } from "@/gen/cmsy/v1/entries_pb";
import { shortId, statusKey } from "./model";

/** The title of an entry in a list or in a link. */
export function useEntryTitle() {
  const { t } = useTranslation();

  return (entry: Pick<EntrySummary, "id" | "title">) =>
    entry.title || t("entries.untitled", { id: shortId(entry.id) });
}

export function StatusBadge({ status, ready }: { status: EntryStatus; ready?: boolean }) {
  const { t } = useTranslation();
  const key = statusKey(status);

  return (
    <span className="inline-flex flex-wrap gap-1">
      <Badge
        variant={key === "published" ? "default" : key === "changed" ? "secondary" : "outline"}
      >
        {t(`entryStatus.${key}`)}
      </Badge>
      {ready && (
        <Badge className="bg-amber-100 text-amber-950 dark:bg-amber-950 dark:text-amber-100">
          {t("entryStatus.ready")}
        </Badge>
      )}
    </span>
  );
}
