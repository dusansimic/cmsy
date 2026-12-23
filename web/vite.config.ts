import { fileURLToPath } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { thirdPartyLicenses } from "./licenses/plugin.ts";

// Each git worktree gets its own ports from mise, so read them from the environment.
const serverUrl = process.env.CMSY_SERVER_URL ?? "http://localhost:8080";

export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
    // The server does not serve a file with a name that starts with a dot.
    thirdPartyLicenses(".licenses.txt"),
  ],
  resolve: {
    alias: { "@": fileURLToPath(new URL("src", import.meta.url)) },
  },
  server: {
    port: Number(process.env.PORT ?? 5173),
    strictPort: true,
    proxy: {
      // A regular expression, so that a page such as /authors stays in the app.
      "^/(rpc|api|auth|media|upload|healthz|readyz)(/|\\?|$)": {
        target: serverUrl,
        // Keep the Host header. The server compares it with the Origin of a request.
        changeOrigin: false,
      },
    },
  },
});
