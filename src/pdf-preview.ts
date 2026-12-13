import { PDFiumWorkerClient } from '@hyzyla/pdfium/worker';
import wasmAsset from '@hyzyla/pdfium/pdfium.wasm?url';
import { fetchWasm, wasmBytes } from './wasm.ts';

export async function loadPDF(file: Blob) {
  const bytes = new Uint8Array(await file.arrayBuffer());
  const worker = await fetchWasm(wasmAsset)
    .then(wasmBytes)
    .then(wasmBinary => PDFiumWorkerClient.spawn({ wasmBinary }))
    .catch(() => {
      throw new Error('Could not load the PDF viewer. Reload the page or download the PDF.');
    });
  let closed = false;
  const close = () => {
    if (closed) return;
    closed = true;
    void worker.destroy().catch(() => {});
  };

  try {
    const pdf = await worker.loadDocument(bytes);
    return {
      pageCount: await pdf.getPageCount(),
      close,
      async render(index: number, canvas: HTMLCanvasElement, scaleFor: (width: number, height: number) => number) {
        const page = await pdf.getPage(index);
        try {
          const { originalWidth, originalHeight } = await page.getOriginalSize();
          if (closed) return;
          const scale = scaleFor(originalWidth, originalHeight);
          if (scale <= 0) throw new Error('Invalid page dimensions.');
          const { width, height, data } = await page.render({ scale, colorSpace: 'RGBA' });
          if (closed) return;
          canvas.width = width;
          canvas.height = height;
          const context = canvas.getContext('2d');
          if (!context) throw new Error('Canvas unavailable.');
          context.putImageData(new ImageData(new Uint8ClampedArray(data), width, height), 0, 0);
        } finally {
          if (!closed) await page.close();
        }
      },
    };
  } catch {
    close();
    throw new Error('Could not preview this PDF. Download to open.');
  }
}
