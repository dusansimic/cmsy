import { availableParallelism } from "node:os";
import { playwright } from "@vitest/browser-playwright";
import { defineConfig, mergeConfig } from "vitest/config";
import viteConfig from "./vite.config.ts";

// The dev server settings, such as a fixed port, are not for tests.
const { server: _server, ...appConfig } = viteConfig;

export default mergeConfig(
  appConfig,
  defineConfig({
    test: {
      // Leave two CPU cores free.
      maxWorkers: Math.max(1, availableParallelism() - 2),
      // CI shows the coverage. There is no minimum.
      coverage: {
        enabled: Boolean(process.env.CI),
        include: ["src/**/*.{ts,tsx}"],
        exclude: ["src/gen/**", "src/test/**", "**/*.test.{ts,tsx}"],
        reporter: [["text-summary", { file: "summary.txt" }]],
      },
      projects: [
        {
          extends: true,
          test: { name: "node", environment: "node", include: ["src/**/*.test.ts"] },
        },
        {
          extends: true,
          test: {
            name: "browser",
            include: ["src/**/*.test.tsx"],
            setupFiles: ["src/test/setup.ts"],
            browser: {
              enabled: true,
              headless: true,
              provider: playwright(),
              instances: [{ browser: "chromium" }],
            },
          },
        },
      ],
    },
  }),
);
