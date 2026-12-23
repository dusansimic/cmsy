import { useTranslation } from "react-i18next";
import { UploadError } from "@/gen/cmsy/v1/assets_pb";
import { formatSize } from "@/lib/format";
import type { Problem } from "./upload-store";

const keys = {
  [UploadError.DENIED]: "DENIED",
  [UploadError.NOT_FOUND]: "NOT_FOUND",
  [UploadError.TOO_LARGE]: "TOO_LARGE",
  [UploadError.EMPTY]: "EMPTY",
  [UploadError.NAME]: "NAME",
  [UploadError.BROKEN_IMAGE]: "BROKEN_IMAGE",
  [UploadError.TOO_MANY_PIXELS]: "TOO_MANY_PIXELS",
  [UploadError.OTHER_KIND]: "OTHER_KIND",
  [UploadError.IN_USE]: "IN_USE",
  [UploadError.BUSY]: "BUSY",
} as const;

const byError: Partial<Record<number, (typeof keys)[keyof typeof keys]>> = keys;

export function useUploadErrorText() {
  const { t } = useTranslation();

  return (problem: Problem): string => {
    if (problem.kind !== "upload") {
      return t(`media.upload.errors.${problem.kind}`);
    }
    if (problem.signedOut) {
      return t("media.upload.errors.SIGNED_OUT");
    }
    if (problem.limit) {
      return t("media.upload.errors.TOO_LARGE_LIMIT", { size: formatSize(problem.limit) });
    }
    return t(`media.upload.errors.${byError[problem.error] ?? "general"}`);
  };
}
