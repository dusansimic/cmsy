import { expect, test } from "vitest";
import { uuidv7 } from "./uuid";

test("makes a UUID of version 7", () => {
  expect(uuidv7(0x0123456789ab)).toMatch(
    /^01234567-89ab-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/,
  );
  expect(uuidv7()).not.toBe(uuidv7());
});
