import { fromBase64, toBase64 } from './crypto.ts';
import { CHUNK_BYTES, MAX_ATTACHMENT_BYTES, MAX_READ_ATTACHMENT_BYTES, PART_BYTES, TAG_BYTES } from './transfer.ts';
import { compressedBlob, expandedBlob } from './compression.ts';

export { compressedBlob };
export { MAX_ATTACHMENT_BYTES } from './transfer.ts';
const encoder = new TextEncoder();

export interface AttachmentDescriptor {
  id: string;
  size: number;
  assetKey: string;
  originalSize?: number;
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
  if (!Number.isSafeInteger(size) || size < 0 || size > MAX_READ_ATTACHMENT_BYTES) {
    throw new Error('Invalid attachment size.');
  }
  return Math.max(1, Math.ceil(size / CHUNK_BYTES));
}

export function encryptedSize(size: number): number {
  return size + chunkCount(size) * TAG_BYTES;
}

export function attachmentContentSize(size: number, originalSize?: number): number {
  chunkCount(size);
  if (originalSize === undefined) return size;
  chunkCount(originalSize);
  if (originalSize <= size) throw new Error('Invalid compressed attachment size.');
  return originalSize;
}

export async function prepareAttachment(blob: Blob, id: string) {
  if (blob.size > MAX_ATTACHMENT_BYTES) throw new Error('Upload limit: 256 MiB total.');
  const chunks = chunkCount(blob.size);
  const bytes = randomBytes(32);
  const key = await crypto.subtle.importKey('raw', bytes, 'AES-GCM', false, ['encrypt']);
  async function* parts() {
    let pending: BlobPart[] = [];
    let used = 0;
    for (let index = 0; index < chunks; index += 1) {
      const start = index * CHUNK_BYTES;
      const end = Math.min(start + CHUNK_BYTES, blob.size);
      const chunk = await blob.slice(start, end).arrayBuffer();
      if (chunk.byteLength !== end - start) throw new Error('Could not read the complete file. Choose it again and retry.');
      const sealed = new Uint8Array(await crypto.subtle.encrypt(parameters(id, blob.size, index), key, chunk));
      const room = PART_BYTES - used;
      if (sealed.byteLength >= room) {
        pending.push(sealed.subarray(0, room));
        yield new Blob(pending);
        pending = [];
        used = 0;
      }
      const remainder = sealed.byteLength >= room ? sealed.subarray(room) : sealed;
      if (remainder.byteLength > 0) {
        pending.push(remainder);
        used += remainder.byteLength;
      }
    }
    if (used > 0) yield new Blob(pending);
  }
  return { key: toBase64(bytes), parts: parts() };
}

export async function sealAttachment(blob: Blob, id: string): Promise<SealedAttachment> {
  const { key, parts } = await prepareAttachment(blob, id);
  const collected: Blob[] = [];
  for await (const part of parts) collected.push(part);
  return { key, blob: new Blob(collected, { type: 'application/octet-stream' }) };
}

export function openAttachment(blob: Blob, descriptor: AttachmentDescriptor): Promise<Blob> {
  return openAttachmentParts([blob], descriptor);
}

export function readAttachment(
  descriptor: AttachmentDescriptor,
  get: (index: number) => Promise<Response>,
  onPart?: () => void,
): Promise<Blob> {
  return openAttachmentParts(fetchParts(encryptedSize(descriptor.size), get, onPart), descriptor);
}

async function* fetchParts(size: number, get: (index: number) => Promise<Response>, onPart?: () => void) {
  for (let offset = 0, index = 0; offset < size; offset += PART_BYTES, index += 1) {
    const part = await (await get(index)).blob();
    if (part.size !== Math.min(PART_BYTES, size - offset)) throw new Error('This attachment is incomplete.');
    yield part;
    onPart?.();
  }
}

async function openAttachmentParts(parts: Iterable<Blob> | AsyncIterable<Blob>, descriptor: AttachmentDescriptor): Promise<Blob> {
  const { id, size, assetKey } = descriptor;
  const contentSize = attachmentContentSize(size, descriptor.originalSize);
  const expected = encryptedSize(size);
  const key = await crypto.subtle.importKey('raw', fromBase64(assetKey), 'AES-GCM', false, ['decrypt']);
  const chunks = chunkCount(size);
  const plaintext: Blob[] = [];
  let tail = new Blob();
  let received = 0;
  let index = 0;
  for await (const part of parts) {
    received += part.size;
    if (received > expected) throw new Error('This attachment is incomplete.');
    const buffer = tail.size ? new Blob([tail, part]) : part;
    let offset = 0;
    for (; index < chunks; index += 1) {
      const length = Math.min(CHUNK_BYTES, size - index * CHUNK_BYTES) + TAG_BYTES;
      if (buffer.size - offset < length) break;
      const chunk = await buffer.slice(offset, offset + length).arrayBuffer();
      plaintext.push(new Blob([await crypto.subtle.decrypt(parameters(id, size, index), key, chunk)]));
      offset += length;
    }
    tail = buffer.slice(offset);
  }
  if (index !== chunks || tail.size) throw new Error('This attachment is incomplete.');
  const opened = new Blob(plaintext, { type: 'application/octet-stream' });
  if (descriptor.originalSize === undefined) return opened;
  return expandedBlob(opened, contentSize);
}
