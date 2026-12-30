import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";
export default defineConfig(({ mode }) => ({
  base: mode === "ugos" ? "./" : "/",
  plugins: [
    vue(),
    ...(mode === "ugos"
      ? [
          {
            name: "ugos-privacy",
            async generateBundle() {
              const { readFile } = await import("node:fs/promises");
              this.emitFile({
                type: "asset",
                fileName: "privacy.html",
                source: await readFile(
                  new URL("../ugos/site/privacy.html", import.meta.url),
                ),
              });
            },
          },
        ]
      : []),
  ],
  build: {
    outDir:
      mode === "ugos" ? "../bin/ugos/rootfs_common/www" : "../backend/dist",
    emptyOutDir: true,
  },
}));
