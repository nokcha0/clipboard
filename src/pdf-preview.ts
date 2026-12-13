import { PDFiumWorkerClient } from '@hyzyla/pdfium/worker';
import wasmAsset from '@hyzyla/pdfium/pdfium.wasm?url';
import { fetchWasm, wasmBytes } from './wasm.ts';

interface PreviewPage {
  element: HTMLElement;
  canvas?: HTMLCanvasElement;
  failed?: boolean;
}

export async function openPDF(file: Blob, scrollRoot?: HTMLElement) {
  const element = document.createElement('div');
  element.className = 'pdf-preview';
  const toolbar = document.createElement('form');
  toolbar.className = 'pdf-toolbar';
  toolbar.setAttribute('aria-label', 'PDF navigation');
  const label = document.createElement('label');
  label.textContent = 'Page';
  const field = document.createElement('input');
  field.type = 'text';
  field.inputMode = 'numeric';
  field.autocomplete = 'off';
  field.value = '1';
  label.append(field);
  const total = document.createElement('span');
  const go = document.createElement('button');
  go.type = 'submit';
  go.className = 'secondary';
  go.textContent = 'Go';
  go.setAttribute('aria-label', 'Go to page');
  const status = document.createElement('span');
  status.className = 'pdf-status';
  status.setAttribute('role', 'status');
  toolbar.append(label, total, go, status);

  const pagesElement = document.createElement('div');
  pagesElement.className = 'pdf-pages';
  element.append(toolbar, pagesElement);

  const bytes = new Uint8Array(await file.arrayBuffer());
  const worker = await fetchWasm(wasmAsset)
    .then(wasmBytes)
    .then((wasmBinary) => PDFiumWorkerClient.spawn({ wasmBinary }))
    .catch(() => {
      throw new Error('Could not load the PDF viewer. Reload the page or download the PDF.');
    });
  const scroller = scrollRoot ?? window;
  const rendered = new Set<PreviewPage>();
  let closed = false;
  let frame = 0;
  let observer: ResizeObserver | undefined;
  const close = () => {
    if (closed) return;
    closed = true;
    observer?.disconnect();
    scroller.removeEventListener('scroll', schedule);
    cancelAnimationFrame(frame);
    for (const page of rendered) release(page);
    void worker.destroy().catch(() => {});
  };

  function release(page: PreviewPage) {
    if (!page.canvas) return;
    page.canvas.width = page.canvas.height = 0;
    page.canvas.remove();
    page.canvas = undefined;
    rendered.delete(page);
  }

  let update: () => void;
  function schedule() {
    if (closed || frame) return;
    frame = requestAnimationFrame(() => {
      frame = 0;
      update();
    });
  }

  try {
    const pdf = await worker.loadDocument(bytes);
    const count = await pdf.getPageCount();
    if (!Number.isSafeInteger(count) || count < 1 || count > 1000) {
      throw new Error('PDF page count is outside the preview limit.');
    }
    total.textContent = `of ${count}`;
    field.setAttribute('aria-description', `of ${count}`);
    field.style.setProperty('--pdf-page-digits', String(String(count).length));
    const pages = Array.from({ length: count }, (): PreviewPage => {
      const page = document.createElement('div');
      page.className = 'pdf-page';
      return { element: page };
    });
    const fragment = document.createDocumentFragment();
    for (const page of pages) fragment.append(page.element);
    pagesElement.append(fragment);

    const render = async (index: number) => {
      const handle = await pdf.getPage(index);
      try {
        const { originalWidth, originalHeight } = await handle.getOriginalSize();
        const scale = Math.min(1500 / originalWidth, 2400 / originalHeight);
        if (!Number.isFinite(scale) || scale <= 0 ||
            originalWidth * scale < 1 || originalHeight * scale < 1) {
          throw new Error('Invalid page dimensions');
        }
        const { width, height, data } = await handle.render({ scale, colorSpace: 'RGBA' });
        if (closed) return;
        const canvas = document.createElement('canvas');
        canvas.width = width;
        canvas.height = height;
        canvas.setAttribute('role', 'img');
        canvas.setAttribute('aria-label', `PDF page ${index + 1} of ${count}`);
        const context = canvas.getContext('2d');
        if (!context) throw new Error('Canvas unavailable');
        context.putImageData(new ImageData(new Uint8ClampedArray(data), width, height), 0, 0);
        const page = pages[index];
        page.element.style.aspectRatio = `${width} / ${height}`;
        page.element.append(canvas);
        page.canvas = canvas;
        rendered.add(page);
      } finally {
        if (!closed) await handle.close();
      }
    };
    await render(0);

    // Placeholders keep their measured height even after the canvas is released.
    const pageAt = (offset: number) => {
      let low = 0;
      let high = count - 1;
      while (low < high) {
        const middle = Math.floor((low + high) / 2);
        const page = pages[middle].element;
        if (page.offsetTop + page.offsetHeight <= offset) low = middle + 1;
        else high = middle;
      }
      return low;
    };

    let current = 0;
    let rendering = false;
    let editing = false;
    const setCurrent = (index: number) => {
      if (index !== current && !toolbar.contains(document.activeElement)) editing = false;
      current = index;
      if (!editing) field.value = String(index + 1);
    };
    update = () => {
      if (!element.isConnected || !pagesElement.offsetWidth) return;
      const top = Math.max(0, toolbar.getBoundingClientRect().bottom - pagesElement.getBoundingClientRect().top);
      const candidate = pageAt(top + 1);
      const remainingScroll = scrollRoot
        ? scrollRoot.scrollHeight - scrollRoot.clientHeight - scrollRoot.scrollTop
        : document.documentElement.scrollHeight - window.innerHeight - window.scrollY;
      setCurrent(top > 0 && remainingScroll <= 1 ? count - 1 : candidate);

      // Retain a small neighborhood, even across large jumps. Only one worker
      // render runs at a time so fast scrolling doesn't queue obsolete pages.
      const first = Math.max(0, candidate - 1);
      const last = Math.min(count - 1, Math.max(current + 1, pageAt(top + (scrollRoot?.clientHeight ?? innerHeight))));
      for (const page of rendered) {
        const offset = page.element.offsetTop;
        if (offset < pages[first].element.offsetTop || offset > pages[last].element.offsetTop) release(page);
      }
      if (rendering) return;
      const pending = (index: number) => !pages[index].canvas && !pages[index].failed;
      let next = current;
      if (!pending(next)) {
        next = first;
        while (next <= last && !pending(next)) next++;
      }
      if (next > last) return;
      rendering = true;
      void render(next).catch(() => {
        if (closed) return;
        const page = pages[next];
        page.failed = true;
        const note = document.createElement('p');
        note.className = 'file-view-note';
        note.textContent = `Could not preview page ${next + 1}. Download to open.`;
        page.element.append(note);
      }).finally(() => {
        rendering = false;
        schedule();
      });
    };

    field.addEventListener('input', () => { editing = true; status.textContent = ''; });
    toolbar.addEventListener('submit', (event) => {
      event.preventDefault();
      const value = field.value.trim();
      const number = Number(value);
      if (!/^\d+$/.test(value) || number < 1 || number > count) {
        status.textContent = `Enter a page from 1 to ${count}.`;
        return;
      }
      status.textContent = '';
      editing = false;
      setCurrent(number - 1);
      const pageTop = pages[current].element.getBoundingClientRect().top;
      const viewportTop = scrollRoot?.getBoundingClientRect().top ?? 0;
      scroller.scrollBy({ top: pageTop - viewportTop - toolbar.offsetHeight, behavior: 'instant' });
      schedule();
    });
    scroller.addEventListener('scroll', schedule, { passive: true });
    observer = new ResizeObserver(schedule);
    observer.observe(pagesElement);
    observer.observe(toolbar);
    if (scrollRoot) observer.observe(scrollRoot);
    return { element, close };
  } catch {
    close();
    throw new Error('Could not preview this PDF. Download to open.');
  }
}
