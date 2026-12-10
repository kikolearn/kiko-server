// The board page: Space or → goes to the next question, ← back; the button makes it full screen.
// The links are htmx-boosted (the page is swapped in place), so full screen stays on.
document.addEventListener('keydown', (e) => {
  if (e.target instanceof HTMLInputElement || e.metaKey || e.ctrlKey || e.altKey) return;
  const go = (id) => {
    const link = document.getElementById(id);
    if (link) { e.preventDefault(); link.click(); }
  };
  if (e.key === 'ArrowRight' || e.key === ' ' || e.key === 'PageDown') go('next');
  if (e.key === 'ArrowLeft' || e.key === 'PageUp') go('back');
});
document.addEventListener('click', (e) => {
  if (!(e.target instanceof Element) || !e.target.closest('#full-screen')) return;
  if (document.fullscreenElement) document.exitFullscreen();
  else document.documentElement.requestFullscreen?.();
});
