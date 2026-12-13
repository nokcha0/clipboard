import { CHUNK_BYTES } from './transfer.ts';

async function collect(stream: ReadableStream<Uint8Array<ArrayBuffer>>, limit: number): Promise<Blob | undefined> {
  const reader = stream.getReader();
  const parts: Blob[] = [];
  let pending: BlobPart[] = [];
  let buffered = 0;
  let size = 0;
  try {
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      size += value.byteLength;
      if (size > limit) return undefined;
      pending.push(value);
      buffered += value.byteLength;
      if (buffered >= CHUNK_BYTES) {
        parts.push(new Blob(pending));
        pending = [];
        buffered = 0;
      }
    }
    return new Blob([...parts, ...pending]);
  } finally {
    await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
}

export async function compressedBlob(blob: Blob, progress: (percent: number) => void): Promise<Blob> {
  if (blob.size === 0) return blob;
  let consumed = 0;
  let reported = 0;
  const meter = new TransformStream<Uint8Array<ArrayBuffer>, Uint8Array<ArrayBuffer>>({
    transform(chunk, controller) {
      controller.enqueue(chunk);
      consumed += chunk.byteLength;
      const percent = Math.floor(100 * consumed / blob.size);
      if (percent > reported) {
        reported = percent;
        progress(percent);
      }
    },
  });
  const stream = blob.stream().pipeThrough(meter).pipeThrough(new CompressionStream('gzip'));
  return await collect(stream, blob.size - 1) ?? blob;
}

export async function expandedBlob(blob: Blob, size: number): Promise<Blob> {
  const expanded = await collect(blob.stream().pipeThrough(new DecompressionStream('gzip')), size);
  if (expanded?.size !== size) throw new Error('Invalid compressed attachment size.');
  return expanded;
}
