/** The control of a media field in the entry form. */
import { createQueryOptions, useTransport } from "@connectrpc/connect-query";
import { useQueries } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, ExternalLink, X } from "lucide-react";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useScope } from "@/api/scope-context";
import { returnFocusTo } from "@/components/dialogs";
import { Button } from "@/components/ui/button";
import { AssetService } from "@/gen/cmsy/v1/assets_pb";
import { type Asset, AssetKind } from "@/gen/cmsy/v1/media_pb";
import { homePath } from "@/lib/paths";
import type { NotTaken } from "../entries/entry-store";
import { shortId } from "../entries/model";
import { altText, kindKey } from "./asset-kinds";
import { AssetPicker } from "./asset-picker";
import { AssetThumb } from "./asset-thumb";
import { UploadList } from "./upload-list";

interface Props {
  label: string;
  multiple: boolean;
  /** The accepted kinds. Empty means all. */
  kinds: AssetKind[];
  value: string[];
  /** The assets of the entry, by ID. */
  assets: Record<string, Asset>;
  /** The language of the form, for the hint about alternative texts. */
  locale: string;
  localeName: string;
  onSelect: (asset: Asset) => void;
  onChange: (value: string[]) => void;
  /** The uploads that the field waits for. The form takes their files. */
  uploads: number[];
  notTaken: NotTaken[];
  onUpload: (files: File[]) => number[];
}

/**
 * The assets of the value. It asks the server for the ones that the entry does
 * not have, and for pictures without a text: the user can write it in another
 * tab.
 */
function useAssets(value: string[], assets: Record<string, Asset>, locale: string) {
  const transport = useTransport();
  const wanted = value.filter((id) => {
    const asset = assets[id];
    return !asset || (asset.kind === AssetKind.IMAGE && !altText(asset, locale));
  });
  const results = useQueries({
    queries: wanted.map((id) => ({
      ...createQueryOptions(AssetService.method.getAsset, { id }, { transport }),
      retry: false,
    })),
  });

  return (id: string): Asset | undefined => results[wanted.indexOf(id)]?.data?.asset ?? assets[id];
}

export default function MediaControl(props: Props) {
  const { label, multiple, kinds, value, assets, locale, localeName, onSelect, onChange } = props;
  const { uploads, notTaken, onUpload } = props;
  const { t } = useTranslation();
  const home = homePath(useScope());
  const find = useAssets(value, assets, locale);
  const [choosing, setChoosing] = useState<HTMLElement>();
  const [announced, setAnnounced] = useState("");
  const choose = useRef<HTMLButtonElement>(null);

  const nameOf = (id: string) => find(id)?.fileName ?? t("media.unknownAsset", { id: shortId(id) });

  const move = (from: number, to: number) => {
    const next = [...value];
    const [id = ""] = next.splice(from, 1);
    next.splice(to, 0, id);
    setAnnounced(t("entry.moved", { title: nameOf(id), position: to + 1, total: next.length }));
    onChange(next);
  };

  const remove = (id: string) => onChange(value.filter((item) => item !== id));

  const add = (added: Asset[]) => {
    added.forEach(onSelect);
    const ids = added.map((asset) => asset.id).filter((id) => !value.includes(id));
    if (multiple) {
      onChange([...value, ...ids]);
    } else {
      const [last] = added.slice(-1);
      // The dialog closes, so it cannot announce the choice itself.
      setAnnounced(t("media.field.selected", { name: last!.fileName }));
      onChange([last!.id]);
    }
  };

  return (
    <div className="space-y-2">
      {value.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("media.field.none")}</p>
      ) : (
        <ol className="divide-y rounded-lg border">
          {value.map((id, index) => {
            const asset = find(id);
            const name = nameOf(id);
            return (
              <li key={id} className="flex flex-wrap items-center gap-2 p-2">
                {asset && (
                  <AssetThumb
                    asset={asset}
                    sizes="64px"
                    className="size-16 shrink-0 rounded-md bg-muted object-contain"
                  />
                )}
                <span className="min-w-0 flex-1 basis-32 text-sm">
                  <span className="block wrap-anywhere">{name}</span>
                  {asset && (
                    <span className="block text-xs text-muted-foreground">
                      {t(`media.kind.${kindKey(asset.kind)}`)}
                    </span>
                  )}
                  {asset?.kind === AssetKind.IMAGE && locale && !altText(asset, locale) && (
                    <span className="block text-xs text-muted-foreground">
                      {t("media.field.noAlt", { language: localeName })}
                    </span>
                  )}
                </span>
                <span className="flex shrink-0 gap-1">
                  <a
                    href={`${home}/media/${id}`}
                    target="_blank"
                    rel="noreferrer"
                    aria-label={t("entry.openEntry", { title: name })}
                    title={t("entry.openEntry", { title: name })}
                    className="inline-flex size-7 items-center justify-center rounded-md hover:bg-muted"
                  >
                    <ExternalLink aria-hidden="true" className="size-4" />
                  </a>
                  {multiple && (
                    <>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        aria-label={t("entry.moveUp", { title: name })}
                        disabled={index === 0}
                        focusableWhenDisabled
                        onClick={() => move(index, index - 1)}
                      >
                        <ArrowUp aria-hidden="true" />
                      </Button>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        aria-label={t("entry.moveDown", { title: name })}
                        disabled={index === value.length - 1}
                        focusableWhenDisabled
                        onClick={() => move(index, index + 1)}
                      >
                        <ArrowDown aria-hidden="true" />
                      </Button>
                    </>
                  )}
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t("entry.removeEntry", { title: name })}
                    onClick={() => {
                      // The row goes away with the focus.
                      choose.current?.focus();
                      remove(id);
                    }}
                  >
                    <X aria-hidden="true" />
                  </Button>
                </span>
              </li>
            );
          })}
        </ol>
      )}
      <Button
        ref={choose}
        type="button"
        variant="outline"
        size="sm"
        // A long label of a field goes to the next line.
        className="h-auto min-h-7 max-w-full shrink py-1 text-left whitespace-normal"
        onClick={(event) => setChoosing(event.currentTarget)}
      >
        {multiple
          ? t("media.field.add", { field: label })
          : value.length > 0
            ? t("media.field.change", { field: label })
            : t("media.field.choose", { field: label })}
      </Button>
      {/* The dialog has its own list while it is open. */}
      {!choosing && <UploadList show={(upload) => uploads.includes(upload.id)} />}
      <p aria-live="polite" className="sr-only">
        {announced}
      </p>
      {choosing && (
        <AssetPicker
          title={
            multiple
              ? t("media.field.add", { field: label })
              : t("media.field.choose", { field: label })
          }
          kinds={kinds}
          multiple={multiple}
          selected={value}
          uploads={uploads}
          notTaken={notTaken}
          onUpload={onUpload}
          onAdd={add}
          onRemove={remove}
          onClose={() => setChoosing(undefined)}
          returnFocus={returnFocusTo(choosing)}
        />
      )}
    </div>
  );
}
