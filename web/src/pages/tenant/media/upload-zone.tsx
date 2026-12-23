import { Upload as UploadIcon } from "lucide-react";
import { useEffect, useEffectEvent, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";

/** Takes files that are dropped anywhere in the window. Gives true while files are over it. */
function useFileDrop(onFiles: (files: File[]) => void) {
  const [dragging, setDragging] = useState(false);
  const drop = useEffectEvent(onFiles);

  useEffect(() => {
    const hasFiles = (event: DragEvent) => event.dataTransfer?.types.includes("Files") ?? false;
    const over = (event: DragEvent) => {
      if (hasFiles(event)) {
        // Without this, the browser does not allow the drop.
        event.preventDefault();
        setDragging(true);
      }
    };
    const leave = (event: DragEvent) => {
      // The pointer left the window, not only one element.
      if (event.relatedTarget === null) {
        setDragging(false);
      }
    };
    const dropped = (event: DragEvent) => {
      setDragging(false);
      if (hasFiles(event)) {
        // Without this, the browser opens the file and leaves the app.
        event.preventDefault();
        drop([...(event.dataTransfer?.files ?? [])]);
      }
    };
    window.addEventListener("dragover", over);
    window.addEventListener("dragleave", leave);
    window.addEventListener("drop", dropped);
    return () => {
      window.removeEventListener("dragover", over);
      window.removeEventListener("dragleave", leave);
      window.removeEventListener("drop", dropped);
    };
  }, []);

  return dragging;
}

interface ButtonProps {
  label: string;
  multiple: boolean;
  accept?: string | undefined;
  variant?: "default" | "outline";
  onFiles: (files: File[]) => void;
}

/** A button that opens the file window of the browser. */
export function FileButton({ label, multiple, accept, variant, onFiles }: ButtonProps) {
  const input = useRef<HTMLInputElement>(null);

  return (
    <>
      <Button type="button" variant={variant} onClick={() => input.current?.click()}>
        <UploadIcon aria-hidden="true" />
        {label}
      </Button>
      <input
        ref={input}
        type="file"
        hidden
        multiple={multiple}
        accept={accept}
        onChange={(event) => {
          const files = [...(event.target.files ?? [])];
          // The same file can be chosen again.
          event.target.value = "";
          if (files.length > 0) {
            onFiles(files);
          }
        }}
      />
    </>
  );
}

/** The upload button, and the place where files can be dropped. */
export function UploadZone({ multiple, accept, onFiles }: Omit<ButtonProps, "label" | "variant">) {
  const { t } = useTranslation();
  const dragging = useFileDrop((files) => {
    const taken = multiple ? files : files.slice(0, 1);
    if (taken.length > 0) {
      onFiles(taken);
    }
  });

  return (
    <div
      data-dragging={dragging || undefined}
      className="flex flex-wrap items-center gap-3 rounded-xl border border-dashed p-3 data-dragging:border-solid data-dragging:border-foreground data-dragging:bg-muted"
    >
      <FileButton
        label={multiple ? t("media.upload.files") : t("media.upload.file")}
        multiple={multiple}
        accept={accept}
        onFiles={onFiles}
      />
      <p className="text-sm text-muted-foreground">
        {multiple ? t("media.upload.dropMany") : t("media.upload.dropOne")}
      </p>
    </div>
  );
}
