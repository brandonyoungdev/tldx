import { defineConfig } from "astro/config";

export default defineConfig({
  site: "https://tldx.brandonyoung.dev",
  build: { inlineStylesheets: "never" },
  // Inlined scripts would be blocked by the policy in public/_headers.
  vite: { build: { assetsInlineLimit: 0 } },
});
