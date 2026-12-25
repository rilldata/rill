import path from "node:path";
import { fileURLToPath } from "node:url";
import { svelte } from "@sveltejs/vite-plugin-svelte";
import { defineConfig } from "vite";

const rootDir = fileURLToPath(new URL(".", import.meta.url));
const previewRoot = path.resolve(
  rootDir,
  "src/features/components/charts/vbi/preview",
);

export default defineConfig({
  root: previewRoot,
  css: {
    postcss: rootDir,
  },
  resolve: {
    alias: {
      "@rilldata/web-common": path.resolve(rootDir, "src"),
    },
  },
  plugins: [svelte()],
  server: {
    host: "127.0.0.1",
    port: 5179,
    strictPort: false,
    fs: {
      allow: [rootDir, path.resolve(rootDir, "..")],
    },
  },
});
