(() => {
  // Keep this outside the versioned bundle so cached HTML can recover even
  // when the JavaScript entry point itself has been replaced.
  const key = `clipboard:startup-reload:${location.pathname}`;
  let failed = false;
  let ready = false;
  function recover() {
    if (failed || ready) return;
    failed = true;
    try {
      if (!sessionStorage.getItem(key)) {
        sessionStorage.setItem(key, '1');
        location.reload();
        return;
      }
    } catch {
      // Without session storage, an automatic reload could loop.
    }

    function showRetry() {
      const message = document.getElementById('pin-message') ?? document.getElementById('shared-message');
      message.classList.add('error');
      message.textContent = 'Clipboard couldn’t load.';
      const button = document.getElementById('reload-clipboard');
      button.hidden = false;
      button.addEventListener('click', () => location.reload());
    }
    if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', showRetry, { once: true });
    else showRetry();
  }

  window.addEventListener('error', (event) => {
    if (event.target instanceof HTMLScriptElement && event.target.type === 'module') recover();
  }, true);
  window.addEventListener('clipboard:startup-error', recover);
  window.addEventListener('clipboard:startup-ready', () => {
    ready = true;
    try {
      sessionStorage.removeItem(key);
    } catch {
      // The page is already running.
    }
  }, { once: true });
})();
