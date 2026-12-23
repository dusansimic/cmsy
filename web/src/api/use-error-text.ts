import { Code, ConnectError } from "@connectrpc/connect";
import { formatDuration, intervalToDuration } from "date-fns";
import { useTranslation } from "react-i18next";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { errorDetail, reasonKeys, violationField } from "./errors";

const codeKeys = {
  [Code.Unavailable]: "errors.unavailable",
  [Code.PermissionDenied]: "errors.permissionDenied",
  [Code.NotFound]: "errors.notFound",
  [Code.InvalidArgument]: "errors.invalid",
  [Code.Aborted]: "errors.aborted",
} as const;

const byCode: Partial<Record<Code, (typeof codeKeys)[keyof typeof codeKeys]>> = codeKeys;

/** Gives the text of an error for the user. The message of the server is not shown. */
export function useErrorText() {
  const { t } = useTranslation();

  return (error: unknown): string => {
    const detail = errorDetail(error);
    if (detail?.reason === ErrorReason.RATE_LIMITED) {
      const seconds = Math.max(1, Number(detail.retryAfterSeconds));
      const time = formatDuration(intervalToDuration({ start: 0, end: seconds * 1000 }));
      return t("errors.reason.RATE_LIMITED", { time });
    }
    const key = detail && detail.reason !== ErrorReason.UNSPECIFIED && reasonKeys[detail.reason];
    if (key) {
      // Some texts name the content type, field or language with the problem.
      return t(key, { subject: detail.subject });
    }
    // The request got no answer, for example because there is no network.
    if (error instanceof ConnectError && error.cause instanceof TypeError) {
      return t("errors.network");
    }
    if (violationField(error) !== undefined) {
      return t("errors.invalidValue");
    }
    return t(byCode[ConnectError.from(error).code] ?? "errors.general");
  };
}
