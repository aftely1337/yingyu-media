import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import { createPlayerHoverStylesPlugin } from "./playerStyles.mjs";
import { readFileSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import {
  brotliCompressSync,
  constants as zlibConstants,
  gzipSync,
} from "node:zlib";

const frontendPackage = JSON.parse(readFileSync(new URL("./frontend-package.json", import.meta.url), "utf8"));
const frontendVersion = process.env.YINGYU_VERSION || JSON.parse(readFileSync(new URL("./package.json", import.meta.url), "utf8")).version;
const frontendAssetBase = `/_frontend/${frontendPackage.name}/${frontendVersion}/`;
function precompressBuildAssets(): Plugin {
  return {
    name: "precompress-build-assets",
    apply: "build",
    enforce: "post",
    writeBundle(options, bundle) {
      if (!options.dir) {
        throw new Error("precompress-build-assets requires a directory output");
      }
      for (const output of Object.values(bundle)) {
        if (!output.fileName.startsWith("assets/") || !/\.(?:css|js|json|svg)$/.test(output.fileName)) {
          continue;
        }
        // Read the file Rollup actually wrote. Vite removes internal CSS
        // markers after generateBundle hooks, so compressing the in-memory
        // asset there can create a sidecar that differs from the final hashed
        // resource despite sharing its URL.
        const assetPath = resolve(options.dir, output.fileName);
        const source = readFileSync(assetPath);
        if (source.byteLength < 1024) continue;

        writeFileSync(
          `${assetPath}.br`,
          brotliCompressSync(source, {
            params: {
              [zlibConstants.BROTLI_PARAM_QUALITY]: 9,
            },
          })
        );
        writeFileSync(`${assetPath}.gz`, gzipSync(source, { level: 9 }));
      }
    },
  };
}

export default defineConfig(({ command }) => ({
  base: command === "build" ? frontendAssetBase : "/",
  plugins: [react(), createPlayerHoverStylesPlugin(), precompressBuildAssets(), {
    name: "bundled-frontend-manifest",
    generateBundle() {
      this.emitFile({ type: "asset", fileName: "frontend.json", source: JSON.stringify({ ...frontendPackage, version: frontendVersion }, null, 2) + "\n" });
    },
  }],
  // Keep the player's module visible to the style adapter during development.
  optimizeDeps: { exclude: ["artplayer"] },
  resolve: {
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
    },
  },
}));
