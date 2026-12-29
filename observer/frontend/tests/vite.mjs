// Only the test build replaces Wails, preserving the generated bindings.
import { fileURLToPath } from "node:url";
export default {
  resolve: {
    alias: {
      "@wailsio/runtime": fileURLToPath(
        new URL("./runtime.mjs", import.meta.url),
      ),
    },
  },
  build: { outDir: "dist-test", emptyOutDir: true },
};
