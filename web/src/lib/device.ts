type Rule = [RegExp, string];

// The order matters: Edge and Opera also say "Chrome", and Chrome says "Safari".
const browsers: Rule[] = [
  [/Edg(e|A|iOS)?\//, "Edge"],
  [/OPR\//, "Opera"],
  [/Firefox\/|FxiOS\//, "Firefox"],
  [/Chrome\/|CriOS\//, "Chrome"],
  [/Safari\//, "Safari"],
];

const systems: Rule[] = [
  [/Android/, "Android"],
  [/iPhone|iPad|iPod/, "iOS"],
  [/Windows/, "Windows"],
  [/Mac OS X|Macintosh/, "macOS"],
  [/Linux|X11/, "Linux"],
];

const find = (rules: Rule[], text: string) => rules.find(([pattern]) => pattern.test(text))?.[1];

/** The browser and the system of a user agent, if they are known. */
export function parseDevice(userAgent: string): { browser: string; system: string } | undefined {
  const browser = find(browsers, userAgent);
  const system = find(systems, userAgent);
  return browser && system ? { browser, system } : undefined;
}
