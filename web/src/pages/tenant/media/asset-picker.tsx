/** The dialog to choose assets from the library, and to upload new ones. */
import { useEffect, useEffectEvent, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { ModalDialog, type ReturnFocus } from "@/components/dialogs";
import { Button } from "@/components/ui/button";
import type { Asset, AssetKind } from "@/gen/cmsy/v1/media_pb";
import type { NotTaken } from "../entries/entry-store";
import { acceptAttribute } from "./asset-kinds";
import { AssetLibrary, firstView } from "./asset-library";
import { UploadList } from "./upload-list";
import type { Upload } from "./upload-store";
import { UploadZone } from "./upload-zone";
import { useUploads } from "./use-uploads";

interface Props {
  title: string;
  /** The kinds that the field accepts. Empty means all. */
  kinds: AssetKind[];
  multiple: boolean;
  selected: string[];
  /** The uploads that the field waits for. */
  uploads: number[];
  notTaken: NotTaken[];
  /** Uploads files for the field. The field takes them when they are ready. */
  onUpload: (files: File[]) => number[];
  /** Adds assets to the value. With one value, the last one counts. */
  onAdd: (assets: Asset[]) => void;
  onRemove: (id: string) => void;
  onClose: () => void;
  returnFocus: ReturnFocus;
}

export function AssetPicker(props: Props) {
  const { title, kinds, multiple, selected, notTaken, onAdd, onRemove, onClose } = props;
  const { returnFocus } = props;
  const { t } = useTranslation();
  const [view, setView] = useState(firstView);
  const [announced, setAnnounced] = useState("");
  const { uploads } = useUploads();
  // The uploads that this dialog started, and the ones that are not done.
  const [added, setAdded] = useState<number[]>([]);
  const waiting = useRef(new Set<number>());
  const refused = notTaken.filter((item) => item.reason === "kind" && added.includes(item.id));

  const announceSelected = (assets: Asset[], count: number) =>
    setAnnounced(
      t("media.picker.selected", { name: assets.map((asset) => asset.fileName).join(", "), count }),
    );

  const pick = (asset: Asset) => {
    if (multiple && selected.includes(asset.id)) {
      onRemove(asset.id);
      setAnnounced(t("media.picker.removed", { name: asset.fileName, count: selected.length - 1 }));
      return;
    }
    onAdd([asset]);
    if (multiple) {
      announceSelected([asset], new Set([...selected, asset.id]).size);
    } else {
      onClose();
    }
  };

  /** The field has the new files already. The dialog tells it, or closes. */
  const done = useEffectEvent((now: Upload[]) => {
    const ready = now.filter((upload) => upload.state === "done" && waiting.current.has(upload.id));
    ready.forEach((upload) => waiting.current.delete(upload.id));
    const taken = ready.filter((upload) => !notTaken.some((item) => item.id === upload.id));
    if (taken.length === 0) {
      return;
    }
    if (multiple) {
      announceSelected(
        taken.map((upload) => upload.asset!),
        selected.length,
      );
    } else {
      onClose();
    }
  });

  useEffect(() => {
    done(uploads);
  }, [uploads]);

  return (
    <ModalDialog title={title} onClose={onClose} returnFocus={returnFocus} wide>
      <div className="min-w-0 space-y-4">
        <UploadZone
          multiple={multiple}
          accept={acceptAttribute(kinds)}
          onFiles={(files) => {
            const ids = props.onUpload(files);
            ids.forEach((id) => waiting.current.add(id));
            setAdded((earlier) => [...earlier, ...ids]);
          }}
        />
        <UploadList
          show={(upload) => added.includes(upload.id) || props.uploads.includes(upload.id)}
        />
        {refused.length > 0 && (
          <p role="alert" className="text-sm text-destructive wrap-anywhere">
            {t("media.picker.refused", { names: refused.map((item) => item.name).join(", ") })}
          </p>
        )}
        <AssetLibrary
          view={view}
          onView={setView}
          kinds={kinds}
          picking={{ selected, onPick: pick }}
        />
        <p aria-live="polite" className="sr-only">
          {announced}
        </p>
        <div className="flex justify-end">
          <Button type="button" variant="outline" onClick={onClose}>
            {multiple ? t("common.done") : t("common.cancel")}
          </Button>
        </div>
      </div>
    </ModalDialog>
  );
}
