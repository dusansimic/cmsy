/** An error of the connection to cmsy, or of its answer. The text never has a token. */
export class CmsyError extends Error {
  override name = "CmsyError";
  /** The HTTP status, if the server answered. */
  readonly status: number | undefined;
  /** The `code` of the problem, for example `not_found`. */
  readonly code: string | undefined;
  /** The wrong parameter of the request. */
  readonly parameter: string | undefined;
  /** The `detail` of the problem. */
  readonly detail: string | undefined;

  constructor(
    message: string,
    problem: { status?: number; code?: string; parameter?: string; detail?: string } = {},
  ) {
    super(message);
    this.status = problem.status;
    this.code = problem.code;
    this.parameter = problem.parameter;
    this.detail = problem.detail;
  }
}

/** Says that an object is a JSON object, not an array and not null. */
export function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
