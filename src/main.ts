import './style.css';
import goRuntimeURL from './generated/wasm_exec.js?url';
import wasmURL from './generated/clipboard.wasm?url';
import * as vault from './crypto.ts';
import * as attachments from './attachments.ts';
import { createStore, readShare, type ClipboardStore } from './storage/r2.ts';
import { fetchWasm, wasmBytes } from './wasm.ts';
import { LARGE_UPLOAD_BYTES, MAX_ATTACHMENT_BYTES, MAX_PREVIEW_BYTES, MAX_READ_ATTACHMENT_BYTES } from './transfer.ts';

interface GoRuntime {
  importObject: WebAssembly.Imports;
  run(instance: WebAssembly.Instance): Promise<void>;
}

interface ClipboardPlatform {
  store: ClipboardStore;
  readShare: typeof readShare;
  loadPDF: typeof import('./pdf-preview.ts').loadPDF;
  vault: typeof vault;
  attachments: typeof attachments;
  readSetting: typeof readSetting;
  writeSetting: typeof writeSetting;
  browserFingerprint: () => Promise<string>;
  formatDate: (ms: number) => string;
  textBlob: (text: string) => Blob;
  typedBlob: (blob: Blob, type: string) => Blob;
  copy: (text: string) => Promise<void>;
  copyAttachment: (pending: Promise<Blob>) => Promise<void>;
  maxAttachmentBytes: number;
  maxReadAttachmentBytes: number;
  largeUploadBytes: number;
  maxPreviewBytes: number;
  supportsCompression: boolean;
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
    localStorage.setItem(key, value);
    return true;
  } catch {
    return false;
  }
}

let fingerprint: Promise<string> | undefined;
async function browserFingerprint(): Promise<string> {
  fingerprint ??= import('@fingerprintjs/fingerprintjs')
    .then(({ load }) => load({ monitoring: false }))
    .then(agent => agent.get())
    .then(result => result.visitorId)
    .catch(() => '');
  let timer = 0;
  try {
    return await Promise.race([
      fingerprint,
      new Promise<string>(resolve => { timer = window.setTimeout(() => resolve(''), 700); }),
    ]);
  } finally {
    window.clearTimeout(timer);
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

async function loadPDF(file: Blob) {
  const viewer = await import('./pdf-preview.ts').catch(() => {
    throw new Error('Could not load the PDF viewer. Reload the page or download the PDF.');
  });
  return viewer.loadPDF(file);
}

async function start() {
  if (window.self !== window.top) {
    throw new Error('Open Clipboard in its own tab.');
  }
  if (!globalThis.isSecureContext || !globalThis.crypto?.subtle) {
    throw new Error('Open the clipboard over HTTPS or localhost to use encryption.');
  }
  const frontend = await loadFrontend().catch(() => {
    window.dispatchEvent(new Event('clipboard:startup-error'));
    return null;
  });
  if (!frontend) return;
  globalThis.clipboardPlatform = {
    store: createStore(), readShare, vault, attachments, readSetting, writeSetting, browserFingerprint,
    maxAttachmentBytes: MAX_ATTACHMENT_BYTES,
    maxReadAttachmentBytes: MAX_READ_ATTACHMENT_BYTES,
    largeUploadBytes: LARGE_UPLOAD_BYTES,
    maxPreviewBytes: MAX_PREVIEW_BYTES,
    supportsCompression: typeof CompressionStream === 'function' && typeof DecompressionStream === 'function',
    loadPDF,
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
