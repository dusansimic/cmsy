/** Reads a value of the state of a history entry. It can have any content. */
export function stateValue(state: unknown, key: string): unknown {
  return typeof state === "object" && state !== null
    ? Object.getOwnPropertyDescriptor(state, key)?.value
    : undefined;
}
