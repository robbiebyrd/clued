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

  // Keep the scroll position across re-renders of the same document.
  const state = vscode.getState() || {};
  const page = document.title;
  if (state.page === page && typeof state.scrollY === 'number') {
    window.scrollTo(0, state.scrollY);
  }
  let pending = false;
  window.addEventListener('scroll', () => {
    if (pending) return;
    pending = true;
    requestAnimationFrame(() => {
      pending = false;
      vscode.setState({ page, scrollY: window.scrollY });
    });
  });
})();
