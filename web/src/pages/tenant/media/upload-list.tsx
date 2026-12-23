import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { useScope } from "@/api/scope-context";
import { Button } from "@/components/ui/button";
import { formatSize } from "@/lib/format";
import { homePath } from "@/lib/paths";
import { useUploadErrorText } from "./upload-errors";
import { isRunning, type Upload } from "./upload-store";
import { useUploads } from "./use-uploads";

/**
 * Tells a screen reader when uploads start and end, not each step of them. An
 * upload that ended can have left the list, so it counts in all uploads.
 */
function useAnnouncement(uploads: Upload[], all: Upload[]) {
  const { t } = useTranslation();
  const [batch, setBatch] = useState<{ ids: number[]; text: string }>({ ids: [], text: "" });
  const running = uploads.filter(isRunning).map((upload) => upload.id);
  const added = running.filter((id) => !batch.ids.includes(id));

  if (added.length > 0) {
    setBatch({
      ids: [...batch.ids, ...added],
      text: batch.ids.length > 0 ? batch.text : t("media.upload.started", { count: added.length }),
    });
  } else if (running.length === 0 && batch.ids.length > 0) {
    const count = (state: Upload["state"]) =>
      all.filter((upload) => batch.ids.includes(upload.id) && upload.state === state).length;
    const done = count("done");
    const failed = count("failed");
    const text = [
      done > 0 && t("media.upload.finished", { count: done }),
      failed > 0 && t("media.upload.failedCount", { count: failed }),
    ];
    setBatch({ ids: [], text: text.filter(Boolean).join(" ") });
  }
  return batch.text;
}

interface Props {
  /** Which uploads of the tenant the list shows. */
  show?: (upload: Upload) => boolean;
  /** A link to the details of each new file. */
  links?: boolean;
}

export function UploadList({ show = () => true, links = false }: Props) {
  const { t } = useTranslation();
  const home = homePath(useScope());
  const errorText = useUploadErrorText();
  const { store, uploads } = useUploads();
  const shown = uploads.filter(show);
  const spoken = useAnnouncement(shown, uploads);
  const region = useRef<HTMLDivElement>(null);

  // The button goes away with the focus.
  const act = (action: () => void) => {
    region.current?.focus();
    action();
  };

  const status = (upload: Upload) => {
    const { state, sent, file, asset, problem } = upload;
    if (state === "waiting") {
      return (
        <p className="text-muted-foreground">
          {t(upload.busy ? "media.upload.serverBusy" : "media.upload.waiting")}
        </p>
      );
    }
    if (state === "sending") {
      const percent = file.size > 0 ? Math.floor((100 * Math.min(sent, file.size)) / file.size) : 0;
      return (
        <div className="flex items-center gap-2">
          <progress
            // Without the own colours, an empty bar looks full in some browsers.
            className="h-2 min-w-0 flex-1 appearance-none overflow-hidden rounded-full bg-muted [&::-moz-progress-bar]:bg-primary [&::-webkit-progress-bar]:bg-muted [&::-webkit-progress-value]:bg-primary"
            max={100}
            value={percent}
            aria-label={t("media.upload.progress", { name: file.name })}
          />
          <span className="shrink-0 text-muted-foreground tabular-nums">
            {sent >= file.size ? t("media.upload.processing") : `${percent}%`}
          </span>
        </div>
      );
    }
    if (state === "failed") {
      return <p className="text-destructive">{problem && errorText(problem)}</p>;
    }
    return (
      <p className="text-muted-foreground">
        {t("media.upload.done")}
        {links && asset && (
          <>
            {" "}
            <Link to={`${home}/media/${asset.id}`} className="underline underline-offset-4">
              {t("media.upload.details", { name: asset.fileName })}
            </Link>
          </>
        )}
      </p>
    );
  };

  return (
    <div ref={region} tabIndex={-1} className="rounded-lg">
      <p aria-live="polite" className="sr-only">
        {spoken}
      </p>
      {shown.length > 0 && (
        <div className="space-y-2">
          <ul
            aria-label={t("media.upload.list")}
            className="max-h-72 divide-y overflow-y-auto rounded-lg border text-sm"
          >
            {shown.map((upload) => {
              const { name, size } = upload.file;
              return (
                <li key={upload.id} className="space-y-1 p-2">
                  <div className="flex flex-wrap items-center gap-x-2">
                    <span className="min-w-0 flex-1 basis-40 font-medium wrap-anywhere">
                      {name}
                    </span>
                    <span className="text-muted-foreground">{formatSize(size)}</span>
                    {/* The buttons stay together on a narrow screen. */}
                    <span className="ml-auto flex gap-1 empty:hidden">
                      {upload.state === "failed" && (
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          aria-label={t("media.upload.retryName", { name })}
                          onClick={() => act(() => store.retry(upload.id))}
                        >
                          {t("media.upload.retry")}
                        </Button>
                      )}
                      {/* After the last byte, the server keeps the file anyway. */}
                      {(upload.state === "waiting" ||
                        (upload.state === "sending" && upload.sent < size)) && (
                        <Button
                          type="button"
                          variant="ghost"
                          size="sm"
                          aria-label={t("media.upload.cancelName", { name })}
                          onClick={() => act(() => store.remove(upload.id))}
                        >
                          {t("common.cancel")}
                        </Button>
                      )}
                      {upload.state === "failed" && (
                        <Button
                          type="button"
                          variant="ghost"
                          size="sm"
                          aria-label={t("media.upload.removeName", { name })}
                          onClick={() => act(() => store.remove(upload.id))}
                        >
                          {t("media.upload.remove")}
                        </Button>
                      )}
                    </span>
                  </div>
                  {status(upload)}
                </li>
              );
            })}
          </ul>
          {shown.some((upload) => upload.state === "done") && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={() => act(() => store.clearDone())}
            >
              {t("media.upload.clearDone")}
            </Button>
          )}
        </div>
      )}
    </div>
  );
}
