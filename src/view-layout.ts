export function bindViewLayout(): void {
  const preview = document.getElementById('preview-dialog');
  const heading = preview?.querySelector('.preview-header');
  if (preview && heading) {
    const observer = new ResizeObserver(([entry]) => {
      preview.style.setProperty('--preview-header-height', `${entry.contentRect.height}px`);
    });
    observer.observe(heading);
  }

  const content = document.getElementById('shared-content');
  const footer = document.querySelector<HTMLElement>('.shared-footer');
  if (content && footer) {
    content.addEventListener('focusin', (event) => {
      const target = event.target;
      if (!(target instanceof HTMLElement)) return;
      requestAnimationFrame(() => {
        if (document.activeElement !== target || getComputedStyle(footer).position !== 'sticky') return;
        const bounds = target.getBoundingClientRect();
        const footerTop = footer.getBoundingClientRect().top;
        if (bounds.bottom > footerTop - 8) {
          window.scrollBy({ top: bounds.bottom - footerTop + 8, left: 0 });
        }
      });
    });
  }
}
