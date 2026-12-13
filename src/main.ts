import './style.css';
import goRuntimeURL from './generated/wasm_exec.js?url';
import wasmURL from './generated/clipboard.wasm?url';
import * as vault from './crypto.ts';
import * as attachments from './attachments.ts';
import { createStore, readShare, type ClipboardStore } from './storage/r2.ts';
import { bindViewLayout } from './view-layout.ts';
import { fetchWasm, wasmBytes } from './wasm.ts';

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
  readClipboardFiles: () => Promise<File[]>;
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

async function readClipboardFiles(): Promise<File[]> {
  try {
    const items = await navigator.clipboard.read();
    const files: File[] = [];
    for (const item of items) {
      const type = item.types.find((mime) => /^(image|audio|video)\//.test(mime) || mime === 'application/pdf');
      if (!type) continue;
      const blob = await item.getType(type);
      const extension = type.split('/')[1].split('+')[0];
      files.push(new File([blob], `pasted.${extension}`, { type }));
    }
    return files;
  } catch {
    throw new Error('Could not read the clipboard. Try your device’s Paste command or choose a file.');
  }
}

async function loadFrontend() {
  const [response] = await Promise.all([
    fetchWasm(wasmURL),
    loadScript(goRuntimeURL),
  ]);
  const go = new globalThis.Go();
  const { instance } = response.headers.get('content-type')?.split(';')[0] === 'application/wasm'
    ? await WebAssembly.instantiateStreaming(response, go.importObject)
    : await WebAssembly.instantiate(await wasmBytes(response), go.importObject);
  return { go, instance };
}

async function openPDF(file: Blob, scrollRoot?: HTMLElement) {
  const viewer = await import('./pdf-preview.ts').catch(() => {
    throw new Error('Could not load the PDF viewer. Reload the page or download the PDF.');
  });
  return viewer.openPDF(file, scrollRoot);
}

async function start() {
  if (!globalThis.isSecureContext || !globalThis.crypto?.subtle) {
    throw new Error('Open the clipboard over HTTPS or localhost to use encryption.');
  }
  const frontend = await loadFrontend().catch(() => {
    window.dispatchEvent(new Event('clipboard:startup-error'));
    return null;
  });
  if (!frontend) return;
  bindViewLayout();
  globalThis.clipboardPlatform = {
    store: createStore(), readShare, vault, attachments, readSetting, writeSetting, readClipboardFiles,
    openPDF,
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
  window.dispatchEvent(new Event('clipboard:startup-ready'));
  await frontend.go.run(frontend.instance);
}

try {
  await start();
} catch (error) {
  const message = document.getElementById('pin-message') ?? document.getElementById('shared-message');
  if (!message) throw error;
  message.classList.add('error');
  message.textContent = error instanceof Error ? error.message : 'Could not start the clipboard.';
}
