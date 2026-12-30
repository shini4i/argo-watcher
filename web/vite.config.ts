import { existsSync } from 'node:fs';
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { viteStaticCopy } from 'vite-plugin-static-copy';

const apiProxyTarget = process.env.VITE_API_PROXY_TARGET ?? 'http://localhost:8080';
const wsProxyTarget = apiProxyTarget.replace(/^http/, 'ws');

// Vite configuration for the web UI. Provides React fast refresh and local proxying to the Go API.
// Swagger UI assets are copied from swagger-ui-dist into dist/swagger/ during build.
export default defineConfig(({ command }) => {
  // Fail early if the swagger spec hasn't been generated (run "task docs" first).
  if (command === 'build' && !existsSync('public/swagger/swagger.json')) {
    throw new Error(
      'public/swagger/swagger.json not found. Run "task docs" before building.',
    );
  }

  return {
    plugins: [
      react(),
      viteStaticCopy({
        targets: [
          {
            src: 'node_modules/swagger-ui-dist/{swagger-ui.css,swagger-ui-bundle.js,swagger-ui-standalone-preset.js}',
            dest: 'swagger',
            // The plugin preserves the source directory structure, so without this the
            // files land in dist/swagger/node_modules/swagger-ui-dist/ and the swagger
            // page, which loads them by bare name, gets the SPA fallback instead.
            rename: { stripBase: true },
          },
        ],
      }),
    ],
    server: {
      port: 5173,
      proxy: {
        '/api': {
          target: apiProxyTarget,
          changeOrigin: true,
        },
        '/ws': {
          target: wsProxyTarget,
          changeOrigin: true,
          ws: true,
        },
      },
    },
    build: {
      outDir: 'dist',
      // dist/ is served publicly by the Go server, so maps would expose the app's sources.
      sourcemap: false,
      // Inlined assets become data: URLs, and the server's font-src blocks those. Some
      // font subsets are small enough to be inlined by default.
      assetsInlineLimit: 0,
    },
  };
});
