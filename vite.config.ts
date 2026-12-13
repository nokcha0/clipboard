import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join } from 'node:path';
import { defineConfig, loadEnv } from 'vite';

const require = createRequire(import.meta.url);

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd());
  const url = env.VITE_CLIPBOARD_API?.trim();
  let origin = '';
  if (url) {
    const endpoint = new URL(url);
    if (endpoint.protocol !== 'https:' || endpoint.href !== `${endpoint.origin}/`) {
      throw new Error('VITE_CLIPBOARD_API must be the HTTPS origin of the clipboard Worker.');
    }
    origin = ` ${endpoint.origin}`;
  }

  return {
    base: './',
    appType: 'mpa',
    build: { rolldownOptions: { input: ['index.html', 'share.html'] } },
    server: { proxy: { '/api': 'http://127.0.0.1:8787' } },
    preview: { proxy: { '/api': 'http://127.0.0.1:8787' } },
    plugins: [{
      name: 'third-party-notices',
      apply: 'build',
      generateBundle() {
        const packageDir = dirname(require.resolve('@hyzyla/pdfium/package.json'));
        const license = (name: string) => readFileSync(join(packageDir, name), 'utf8');
        this.emitFile({
          type: 'asset',
          fileName: 'pdfium-notices.txt',
          source: `${license('LICENSE.md')}\n\n${license('THIRD_PARTY_NOTICES.md')}`,
        });
        const fingerprintPackage = dirname(require.resolve('@fingerprintjs/fingerprintjs/package.json'));
        this.emitFile({
          type: 'asset',
          fileName: 'fingerprintjs-license.txt',
          source: readFileSync(join(fingerprintPackage, 'LICENSE'), 'utf8'),
        });
      },
    }, {
      name: 'clipboard-csp',
      apply: 'build',
      transformIndexHtml() {
        const content = [
          "default-src 'self'", "script-src 'self' 'wasm-unsafe-eval'", "object-src 'none'",
          "base-uri 'none'", "form-action 'none'", "img-src 'self' blob:", "media-src 'self' blob:",
          "worker-src 'self' blob:",
          `connect-src 'self'${origin}`,
        ].join('; ');
        return [{ tag: 'meta', attrs: { 'http-equiv': 'Content-Security-Policy', content }, injectTo: 'head-prepend' }];
      },
    }],
  };
});
