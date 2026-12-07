import { writeFileSync } from "node:fs";
import { resolve } from "node:path";

import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

const outDir = resolve(import.meta.dirname, "../web/dist");

const keepPlaceholder = {
  name: "keep-gitkeep",
  closeBundle() {
    writeFileSync(resolve(outDir, ".gitkeep"), "");
  },
};

export default defineConfig({
  plugins: [react(), keepPlaceholder],
  build: { outDir, emptyOutDir: true },
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      "/v1": process.env.API_URL ?? "http://127.0.0.1:8080",
      "/grafana": process.env.API_URL ?? "http://127.0.0.1:8080",
    },
  },
});
