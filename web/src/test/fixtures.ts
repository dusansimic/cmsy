import { type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, type HandlerContext } from "@connectrpc/connect";
import { ErrorDetailSchema, type ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { Role, UserSchema, UserStatus } from "@/gen/cmsy/v1/types_pb";

type UserInit = MessageInitShape<typeof UserSchema>;

export const anna = {
  id: "0199c000-0000-7000-8000-000000000001",
  email: "anna@example.com",
  name: "Anna",
  role: Role.ADMIN,
  status: UserStatus.ACTIVE,
  hasPassword: true,
} satisfies UserInit;

export const boris = {
  id: "0199c000-0000-7000-8000-000000000002",
  email: "boris@example.com",
  name: "Boris",
  role: Role.WRITER,
  status: UserStatus.ACTIVE,
  hasPassword: true,
} satisfies UserInit;

export const wanda = {
  id: "0199c000-0000-7000-8000-000000000003",
  email: "wanda@example.com",
  name: "Wanda",
  role: Role.WRITER,
  status: UserStatus.PENDING,
} satisfies UserInit;

/** An error as the server makes it, with a reason. */
export function reasonError(
  reason: ErrorReason,
  code = Code.FailedPrecondition,
  seconds = 0,
  subject = "",
) {
  return new ConnectError("server text that no user must see", code, undefined, [
    { desc: ErrorDetailSchema, value: { reason, retryAfterSeconds: BigInt(seconds), subject } },
  ]);
}

export function signInFirst() {
  return new ConnectError("sign in first", Code.Unauthenticated);
}

/** The headers that show the scope of a call. */
export function scopeOf(context: HandlerContext) {
  return {
    actor: context.requestHeader.get("Cmsy-Actor"),
    tenant: context.requestHeader.get("Cmsy-Tenant"),
  };
}

export const loginPage = (slug: string, providerLabel = "") => ({
  tenantName: slug === "bakery" ? "The Bakery" : "The Mill",
  tenantSlug: slug,
  passwordLogin: true,
  providerLabel,
});
