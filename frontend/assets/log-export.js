// Keep the viewer in place if a log rotates or the server refuses an export.
(() => {
  const zone = document.body.dataset.timezone || 'UTC';
  async function download(url, button, status) {
    if (button.getAttribute('aria-busy') === 'true') return;
    button.setAttribute('aria-busy','true');
    const hint = status.dataset.hint || '';
    const controller = new AbortController();
    const controls = button.form || button;
    const cancel = () => controller.abort();
    controls.addEventListener('change', cancel, {once:true});
    status.textContent = 'Preparing download…';
    try {
      const response = await fetch(url, {mode:'same-origin', cache:'no-store', headers:{Accept:'application/gzip, application/json'}, signal:controller.signal});
      const type = response.headers.get('content-type') || '';
      if (response.redirected || !response.ok || !type.startsWith('application/gzip')) {
        const data = type.includes('application/json') ? await response.json().catch(()=>null) : null;
        if (!controller.signal.aborted) status.textContent = window.panel.responseError(response,data).message;
        return;
      }
      const blob = await response.blob();
      if (controller.signal.aborted || controls.hidden) return;
      if (!blob.size) {
        status.textContent = 'The download was empty. Check the log source and retry.';
        return;
      }
      const link = document.createElement('a');
      link.download = /filename="?([\w.-]+\.gz)/i.exec(response.headers.get('content-disposition'))?.[1] || 'logs.gz';
      link.href = URL.createObjectURL(blob);
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 30000);
      if (status.textContent === 'Preparing download…') status.textContent = hint;
    } catch {
      if (!controller.signal.aborted) status.textContent = 'Download interrupted. Check your connection and try again.';
    } finally {
      controls.removeEventListener('change', cancel);
      button.removeAttribute('aria-busy');
    }
  }

  for (const form of document.querySelectorAll('[data-log-export]')) {
    const {period, from, to} = form.elements;
    const status = form.querySelector('[role=status]');
    function sync() {
      const custom = period.value === 'custom';
      for (const date of [from,to]) {
        date.disabled = !custom;
        date.parentElement.hidden = !custom;
      }
      to.min = from.value;
      status.dataset.hint = zone + ' · Full range · gzip up to 256 MiB';
      status.textContent = status.dataset.hint;
    }
    if (form.dataset.date) {
      from.value = to.value = form.dataset.date;
      if (from.value) {
        period.value = 'custom';
        period.dispatchEvent(new Event('change',{bubbles:true}));
      }
    }
    sync();
    form.addEventListener('change', sync);
    form.addEventListener('submit', e => {
      e.preventDefault();
      if (form.hidden || !form.reportValidity()) return;
      const url = new URL(form.action);
      url.search = new URLSearchParams(new FormData(form));
      download(url,form.querySelector('[type=submit]'),status);
    });
  }
  const archive = document.querySelector('[data-logbox] [data-archive]');
  archive?.addEventListener('change', () => {
    document.querySelector('[data-export-status]').textContent = '';
  });
  archive?.addEventListener('click', e => {
    e.preventDefault();
    if (!archive.hidden && archive.href)
      download(archive.href, archive, document.querySelector('[data-export-status]'));
  });
})();
