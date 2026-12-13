import { fromBase64, toBase64 } from './crypto.ts';

const CHUNK_BYTES = 4 * 1024 * 1024;
export const MAX_ATTACHMENT_BYTES = 256 * 1024 * 1024;
const TAG_BYTES = 16;
const encoder = new TextEncoder();

export interface AttachmentDescriptor {
  id: string;
  size: number;
  assetKey: string;
}

export interface SealedAttachment {
  key: string;
  blob: Blob;
}

function randomBytes(length: number): Uint8Array<ArrayBuffer> {
  return crypto.getRandomValues(new Uint8Array(new ArrayBuffer(length)));
}

function parameters(id: string, size: number, index: number): AesGcmParams {
  const iv = new Uint8Array(new ArrayBuffer(12));
  new DataView(iv.buffer).setUint32(8, index);
  return {
    name: 'AES-GCM',
    iv,
    additionalData: encoder.encode(`web-clipboard-file/v1/${id}/${size}/${index}`),
  };
}

function chunkCount(size: number): number {
  if (!Number.isSafeInteger(size) || size < 0 || size > MAX_ATTACHMENT_BYTES) {
    throw new Error('Choose a file that is 256 MiB or smaller.');
  }
  return Math.max(1, Math.ceil(size / CHUNK_BYTES));
}

export function encryptedSize(size: number): number {
  return size + chunkCount(size) * TAG_BYTES;
}

export async function sealAttachment(blob: Blob, id: string): Promise<SealedAttachment> {
  const chunks = chunkCount(blob.size);
  const bytes = randomBytes(32);
  const key = await crypto.subtle.importKey('raw', bytes, 'AES-GCM', false, ['encrypt']);
  const parts: BlobPart[] = [];
  for (let index = 0; index < chunks; index += 1) {
    const start = index * CHUNK_BYTES;
    const chunk = await blob.slice(start, start + CHUNK_BYTES).arrayBuffer();
    parts.push(await crypto.subtle.encrypt(parameters(id, blob.size, index), key, chunk));
  }
  return { key: toBase64(bytes), blob: new Blob(parts, { type: 'application/octet-stream' }) };
}

export async function openAttachment(blob: Blob, descriptor: AttachmentDescriptor): Promise<Blob> {
  const { id, size, assetKey } = descriptor;
  if (blob.size !== encryptedSize(size)) throw new Error('This attachment is incomplete.');
  const key = await crypto.subtle.importKey('raw', fromBase64(assetKey), 'AES-GCM', false, ['decrypt']);
  const chunks = chunkCount(size);
  const parts: BlobPart[] = [];
  for (let index = 0, offset = 0; index < chunks; index += 1) {
    const length = Math.min(CHUNK_BYTES, size - index * CHUNK_BYTES) + TAG_BYTES;
    const chunk = await blob.slice(offset, offset + length).arrayBuffer();
    parts.push(await crypto.subtle.decrypt(parameters(id, size, index), key, chunk));
    offset += length;
  }
  return new Blob(parts, { type: 'application/octet-stream' });
}
