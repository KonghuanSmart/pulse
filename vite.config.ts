import { defineConfig } from "vite";

export default defineConfig({
  server: {
    port: 5273,
    strictPort: true,
    watch: { ignored: ["**/.mygo/**", "**/build/**"] },
  },
});
