import { fileURLToPath } from 'node:url'
import { resolve } from 'node:path'
import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vitest/config'

// Builds and tests the pages of a plugin that comes as a file. Run it in this folder:
//   HIVEOPS_PLUGIN_WEB=<folder with main.ts> npx vite build --config plugin.vite.config.ts
// main.ts exports mount (see src/pluginEntry.ts). What it needs from HiveOps comes
// from @hiveops and is copied into the bundle.
const folder = process.env.HIVEOPS_PLUGIN_WEB
if (!folder) throw new Error('Set HIVEOPS_PLUGIN_WEB to the folder of the plugin pages.')
const root = resolve(folder), here = (path: string) => fileURLToPath(new URL(path, import.meta.url))
export default defineConfig({
  root, base: './', publicDir: false, plugins: [vue()], cacheDir: here('./node_modules/.vite-plugin'),
  resolve: { alias: [{ find: /^@hiveops\//, replacement: `${here('./src')}/` }, ...['vue', 'vitest'].map(name => ({ find: new RegExp(`^${name}$`), replacement: here(`./node_modules/${name}`) }))] },
  server: { fs: { allow: [root, here('.')] } },
  build: {
    outDir: resolve(root, 'dist'), emptyOutDir: true, cssCodeSplit: false, modulePreload: false, assetsInlineLimit: 0,
    rollupOptions: { input: resolve(root, 'main.ts'), preserveEntrySignatures: 'strict', output: { format: 'es', entryFileNames: 'plugin.js', chunkFileNames: 'assets/[name]-[hash].js', assetFileNames: v => v.names.some(n => n.endsWith('.css')) ? 'plugin.css' : 'assets/[name]-[hash][extname]' } },
  },
})
