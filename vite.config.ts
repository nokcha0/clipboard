import { defineConfig, loadEnv } from 'vite';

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
    build: { rolldownOptions: { input: ['index.html', 'share.html'] } },
    server: { proxy: { '/api': 'http://127.0.0.1:8787' } },
    preview: { allowedHosts: true, proxy: { '/api': 'http://127.0.0.1:8787' } },
    plugins: [{
      name: 'clipboard-csp',
      apply: 'build',
      transformIndexHtml() {
        const content = [
          "default-src 'self'", "script-src 'self' 'wasm-unsafe-eval'", "object-src 'none'",
            "base-uri 'none'", "form-action 'none'", "img-src 'self' blob:", "media-src 'self' blob:",
          `connect-src 'self'${origin}`,
        ].join('; ');
        return [{ tag: 'meta', attrs: { 'http-equiv': 'Content-Security-Policy', content }, injectTo: 'head-prepend' }];
      },
    }],
  };
});
