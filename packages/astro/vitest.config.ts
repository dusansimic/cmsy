import { availableParallelism } from "node:os";
import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    // Leave two CPU cores free.
    maxWorkers: Math.max(1, availableParallelism() - 2),
    include: ["src/**/*.test.ts", "test/**/*.test.ts"],
  },
});
