import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// The console is mounted at /admin/ and its routes (/admin/search, …) are
// paths of their own, so every asset is addressed under that mount. The
// bundle is committed: ../static is embedded by the Go binary, and go build
// and CI need no Node — only a change to the page does.
export default defineConfig({
  base: '/admin/',
  plugins: [react()],
  build: {
    outDir: '../static',
    emptyOutDir: true,
    assetsDir: 'assets',
    // One stylesheet the page links. The Content-Security-Policy has no
    // unsafe-inline: no style may be injected at run time, and no source map
    // travels in the binary.
    cssCodeSplit: false,
    sourcemap: false,
    target: 'es2022',
  },
})
