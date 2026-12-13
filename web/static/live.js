// Live quiz: counts the clocks down between the page's checks with the server (every 2 s).
// An element with data-ms-left shows whole seconds; one with data-ms-total too is a bar.
const started = new WeakMap();
function tick() {
  document.querySelectorAll('[data-ms-left]').forEach((el) => {
    if (!started.has(el)) started.set(el, Date.now());
    const left = Number(el.dataset.msLeft) - (el.dataset.paused === 'true' ? 0 : Date.now() - started.get(el));
    const ms = Math.max(0, left);
    if (el.dataset.msTotal) {
      el.style.width = (100 * ms / Math.max(1, Number(el.dataset.msTotal))) + '%';
    } else {
      const span = el.querySelector('span');
      if (span) span.textContent = String(Math.ceil(ms / 1000));
    }
  });
}
setInterval(tick, 250);
document.addEventListener('htmx:afterSettle', tick);
