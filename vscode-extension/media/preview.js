// The preview page's only script. It never follows a link itself: every
// click is posted to the extension, which decides what may open.
(function () {
  const vscode = acquireVsCodeApi();

  document.addEventListener('click', (event) => {
    const target = event.target instanceof Element ? event.target : null;
    if (!target) return;
    const button = target.closest('button[data-action]');
    // stopPropagation keeps the click from VSCode's own handler on the
    // frame's window, which would open the link a second time.
    if (button) {
      event.preventDefault();
      event.stopPropagation();
      vscode.postMessage({ type: button.getAttribute('data-action') });
      return;
    }
    const anchor = target.closest('a[href]');
    if (anchor) {
      event.preventDefault();
      event.stopPropagation();
      vscode.postMessage({ type: 'link', href: anchor.getAttribute('href') || '' });
    }
  });

  // A task item's box: the extension saves it, and either re-renders the page
  // or answers checkboxFailed. The box stays disabled until then, so a second
  // click cannot race the first.
  document.addEventListener('change', (event) => {
    const box = event.target instanceof Element ? event.target : null;
    const index = box ? box.getAttribute('data-checkbox') : null;
    if (!box || index === null) return;
    vscode.postMessage({ type: 'checkbox', index: Number(index), checked: box.checked, text: box.getAttribute('data-text') || '' });
    box.disabled = true;
  });

  // The extension swaps in another document, or a newer version of this one,
  // without reloading the page. The content is HTML the extension built and
  // escaped; the CSP allows no inline script or handler in it. VSCode's
  // webview host forwards the extension's messages from this page's own
  // origin, so a message from any other origin is not the extension's.
  window.addEventListener('message', (event) => {
    if (event.origin !== window.origin) return;
    const m = event.data;
    // checkboxFailed puts a box back; checkboxSaved confirms it. Both enable it again.
    if (m && (m.type === 'checkboxFailed' || m.type === 'checkboxSaved') && typeof m.index === 'number') {
      const box = document.querySelector('input[data-checkbox="' + m.index + '"]');
      if (box) {
        box.checked = m.checked === true;
        box.disabled = false;
      }
      return;
    }
    if (!m || m.type !== 'render' || typeof m.body !== 'string' || typeof m.title !== 'string') return;
    const root = document.getElementById('root');
    if (!root) return;
    const samePage = document.title === m.title;
    root.innerHTML = m.body;
    markNotApplicable();
    document.title = m.title;
    if (!samePage) window.scrollTo(0, 0);
    vscode.setState({ page: m.title, scrollY: window.scrollY });
  });

  // A [~] item is neither ticked nor open: shown half-ticked. HTML has no
  // attribute for that, only the property.
  function markNotApplicable() {
    document.querySelectorAll('input.task.na').forEach((box) => {
      box.indeterminate = true;
    });
  }
  markNotApplicable();

  // Keep the scroll position across reloads of the same document.
  const state = vscode.getState() || {};
  if (state.page === document.title && typeof state.scrollY === 'number') {
    window.scrollTo(0, state.scrollY);
  }
  let pending = false;
  window.addEventListener('scroll', () => {
    if (pending) return;
    pending = true;
    requestAnimationFrame(() => {
      pending = false;
      vscode.setState({ page: document.title, scrollY: window.scrollY });
    });
  });
})();
