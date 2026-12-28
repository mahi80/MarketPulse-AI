import { defineConfig, loadEnv } from "vite";
import react from "@vitejs/plugin-react";

// Dev server proxies /api to the Go API (default :8080; override with MP_API_URL).
export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, ".", "MP_");
  return {
    plugins: [react()],
    server: {
      port: 5173,
      proxy: {
        "/api": env.MP_API_URL || "http://localhost:8080",
      },
    },
  };
});
