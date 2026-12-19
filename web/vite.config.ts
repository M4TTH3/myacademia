import { cpSync, mkdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { defineConfig, type Plugin } from "vite";

const here = dirname(fileURLToPath(import.meta.url));
const pdfjs = join(here, "node_modules", "pdfjs-dist");

// pdf.js fetches character maps, standard fonts and image decoders at run time. They are copied
// next to the app so nothing comes from a CDN. The decoders are the JavaScript fallbacks, since
// WebAssembly would need 'wasm-unsafe-eval' in the CSP.
function pdfjsAssets(): Plugin {
  let outDir = "dist";
  return {
    name: "pdfjs-assets",
    apply: "build",
    configResolved(c) {
      outDir = c.build.outDir;
    },
    closeBundle() {
      const dest = join(here, outDir, "pdfjs");
      mkdirSync(join(dest, "wasm"), { recursive: true });
      cpSync(join(pdfjs, "cmaps"), join(dest, "cmaps"), { recursive: true });
      cpSync(join(pdfjs, "standard_fonts"), join(dest, "standard_fonts"), { recursive: true });
      for (const f of ["openjpeg_nowasm_fallback.js", "jbig2_nowasm_fallback.js", "LICENSE_OPENJPEG", "LICENSE_PDFJS_OPENJPEG", "LICENSE_JBIG2", "LICENSE_PDFJS_JBIG2"]) {
        cpSync(join(pdfjs, "wasm", f), join(dest, "wasm", f));
      }
      cpSync(join(pdfjs, "LICENSE"), join(dest, "LICENSE"));
    },
  };
}

export default defineConfig({
  plugins: [pdfjsAssets()],
  build: {
    outDir: "dist",
    emptyOutDir: true,
    target: "es2022",
    // No data: URLs: the CSP's font-src is 'self' only.
    assetsInlineLimit: 0,
  },
});
