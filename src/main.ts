import './style.css';
import goRuntimeURL from './generated/wasm_exec.js?url';
import wasmURL from './generated/clipboard.wasm?url';
import * as vault from './crypto.ts';
import * as attachments from './attachments.ts';
import { createStore, readShare, type ClipboardStore } from './storage/r2.ts';

interface GoRuntime {
  importObject: WebAssembly.Imports;
  run(instance: WebAssembly.Instance): Promise<void>;
}

interface ClipboardPlatform {
  store: ClipboardStore;
  readShare: typeof readShare;
  openPDF: typeof import('./pdf-preview.ts').openPDF;
  vault: typeof vault;
  attachments: typeof attachments;
  readSetting: (key: string) => string;
  writeSetting: (key: string, value: string) => boolean;
  formatDate: (ms: number) => string;
  textBlob: (text: string) => Blob;
  typedBlob: (blob: Blob, type: string) => Blob;
  copy: (text: string) => Promise<void>;
  copyAttachment: (pending: Promise<Blob>) => Promise<void>;
}

declare global {
  var Go: new () => GoRuntime;
  var clipboardPlatform: ClipboardPlatform;
}

const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });

function loadScript(src: string): Promise<void> {
  return new Promise((resolve, reject) => {
    const script = document.createElement('script');
    script.src = src;
    script.addEventListener('load', () => resolve());
    script.addEventListener('error', () => reject(new Error('Could not load the Go/WASM runtime.')));
    document.head.append(script);
  });
}

function readSetting(key: string): string {
  try {
    return localStorage.getItem(key) ?? '';
  } catch {
    return '';
  }
}

function writeSetting(key: string, value: string): boolean {
  try {
    if (value) localStorage.setItem(key, value);
    else localStorage.removeItem(key);
    return true;
  } catch {
    return false;
  }
}

try {
  if (!globalThis.isSecureContext || !globalThis.crypto?.subtle) {
    throw new Error('Open the clipboard over HTTPS or localhost to use encryption.');
  }
  const [response] = await Promise.all([
    fetch(wasmURL),
    loadScript(goRuntimeURL),
  ]);
  if (!response.ok) throw new Error('Could not load the Go/WASM frontend.');

  const go = new globalThis.Go();
  globalThis.clipboardPlatform = {
    store: createStore(), readShare, vault, attachments, readSetting, writeSetting,
    openPDF: async (file) => (await import('./pdf-preview.ts')).openPDF(file),
    formatDate: (ms) => dateFormat.format(ms),
    textBlob: (text) => new Blob([text]),
    typedBlob: (blob, type) => new Blob([blob], { type }),
    copy: async (text) => navigator.clipboard.writeText(text),
    copyAttachment: async (pending) => {
      const text = pending.then((blob) => new Blob([blob], { type: 'text/plain' }));
      if (typeof ClipboardItem === 'function' && navigator.clipboard?.write) {
        return navigator.clipboard.write([new ClipboardItem({ 'text/plain': text })]);
      }
      return navigator.clipboard.writeText(await (await text).text());
    },
  };
  const { instance } = response.headers.get('content-type')?.split(';')[0] === 'application/wasm'
    ? await WebAssembly.instantiateStreaming(response, go.importObject)
    : await WebAssembly.instantiate(await response.arrayBuffer(), go.importObject);
  await go.run(instance);
} catch (error) {
  const message = document.getElementById('pin-message') ?? document.getElementById('shared-message');
  if (!message) throw error;
  message.classList.add('error');
  message.textContent = error instanceof Error ? error.message : 'Could not start the clipboard.';
}
