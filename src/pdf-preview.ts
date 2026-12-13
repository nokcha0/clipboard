import { PDFiumWorkerClient } from '@hyzyla/pdfium/worker';
import wasmAsset from '@hyzyla/pdfium/pdfium.wasm?url';

export async function openPDF(file: Blob) {
  const element = document.createElement('div');
  element.className = 'pdf-preview';

  const toolbar = document.createElement('div');
  toolbar.className = 'pdf-toolbar';
  const previous = document.createElement('button');
  previous.type = 'button';
  previous.textContent = 'Previous';
  const next = document.createElement('button');
  next.type = 'button';
  next.textContent = 'Next';
  const status = document.createElement('span');
  status.setAttribute('role', 'status');
  toolbar.append(previous, status, next);

  const canvas = document.createElement('canvas');
  canvas.setAttribute('role', 'img');
  const context = canvas.getContext('2d');
  if (!context) throw new Error('PDF preview unavailable. Download to open.');
  element.append(toolbar, canvas);

  const bytes = new Uint8Array(await file.arrayBuffer());
  const worker = await PDFiumWorkerClient.spawn({ wasmUrl: new URL(wasmAsset, import.meta.url).href });
  let closed = false;
  const close = () => {
    if (closed) return;
    closed = true;
    canvas.width = canvas.height = 0;
    void worker.destroy().catch(() => {});
  };

  try {
    const pdf = await worker.loadDocument(bytes);
    const count = await pdf.getPageCount();
    if (count < 1) throw new Error('Empty PDF');
    let current = 0;
    let rendering = false;

    const render = async (number: number) => {
      const page = await pdf.getPage(number - 1);
      try {
        const { originalWidth, originalHeight } = await page.getOriginalSize();
        const scale = Math.min(1500 / originalWidth, 2400 / originalHeight);
        if (!Number.isFinite(scale) || scale <= 0 ||
            originalWidth * scale < 1 || originalHeight * scale < 1) {
          throw new Error('Invalid page dimensions');
        }
        const { width, height, data } = await page.render({ scale, colorSpace: 'RGBA' });
        if (closed) return;
        canvas.width = width;
        canvas.height = height;
        context.putImageData(new ImageData(new Uint8ClampedArray(data), width, height), 0, 0);
        canvas.setAttribute('aria-label', `PDF page ${number} of ${count}`);
        current = number;
      } finally {
        if (!closed) await page.close();
      }
    };

    const updateControls = () => {
      previous.setAttribute('aria-disabled', String(rendering || current <= 1));
      next.setAttribute('aria-disabled', String(rendering || current >= count));
      status.textContent = `${current} / ${count}`;
    };

    const turn = async (step: number) => {
      const number = current + step;
      if (closed || rendering || number < 1 || number > count) return;
      rendering = true;
      updateControls();
      let failed = false;
      try {
        await render(number);
      } catch {
        failed = true;
      } finally {
        rendering = false;
        if (!closed) {
          updateControls();
          if (failed) status.textContent = `Could not open page ${number}.`;
          else if (element.parentElement?.id === 'preview-content') element.parentElement.scrollTop = 0;
          else if (element.getBoundingClientRect().top < 0) element.scrollIntoView({ block: 'start' });
        }
      }
    };

    await render(1);
    updateControls();
    previous.addEventListener('click', () => void turn(-1));
    next.addEventListener('click', () => void turn(1));
    return { element, close };
  } catch {
    close();
    throw new Error('Could not preview this PDF. Download to open.');
  }
}
