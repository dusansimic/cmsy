import { Code, ConnectError } from "@connectrpc/connect";
import { ViolationsSchema } from "@/gen/buf/validate/validate_pb";
import { ErrorDetailSchema, ErrorReason } from "@/gen/cmsy/v1/errors_pb";

export function errorDetail(error: unknown) {
  return error instanceof ConnectError ? error.findDetails(ErrorDetailSchema)[0] : undefined;
}

/**
 * The session ended, or there is none. A wrong password at login has the same
 * code, but it has a reason.
 */
export function isSignedOut(error: unknown): boolean {
  return (
    error instanceof ConnectError &&
    error.code === Code.Unauthenticated &&
    errorDetail(error) === undefined
  );
}

export function isNotFound(error: unknown): boolean {
  return error instanceof ConnectError && error.code === Code.NotFound;
}

/** The request field that a validation rule of the server refused, in camelCase. */
export function violationField(error: unknown): string | undefined {
  if (!(error instanceof ConnectError)) {
    return undefined;
  }
  const name = error.findDetails(ViolationsSchema)[0]?.violations[0]?.field?.elements[0]?.fieldName;
  return name?.replace(/_([a-z])/g, (_, letter: string) => letter.toUpperCase());
}

type Reason = Exclude<keyof typeof ErrorReason, "UNSPECIFIED" | "RATE_LIMITED">;

const isReason = (name: string): name is Reason =>
  Object.hasOwn(ErrorReason, name) && name !== "UNSPECIFIED" && name !== "RATE_LIMITED";

/** The message key of each reason. The rate limit has its own text with a time. */
export const reasonKeys: Partial<Record<number, `errors.reason.${Reason}`>> = {};
for (const [name, value] of Object.entries(ErrorReason)) {
  if (isReason(name)) {
    reasonKeys[value] = `errors.reason.${name}`;
  }
}
