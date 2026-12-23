import { expect, test } from "vitest";
import { isDark } from "./theme";

test.each([
  { theme: "system", systemDark: false, dark: false },
  { theme: "system", systemDark: true, dark: true },
  { theme: "light", systemDark: true, dark: false },
  { theme: "dark", systemDark: false, dark: true },
] as const)(
  "theme $theme with a dark system $systemDark is dark: $dark",
  ({ theme, systemDark, dark }) => {
    expect(isDark(theme, systemDark)).toBe(dark);
  },
);
