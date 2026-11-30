export function revealLessonControls(page: HTMLElement | null, selector: string, keyboard: boolean) {
  const controls = Array.from(page?.querySelectorAll<HTMLElement>(selector) ?? []);
  const first = controls[0];
  if (!first) return;

  if (keyboard) first.focus({ preventScroll: true });
  const viewport = window.visualViewport;
  const viewTop = viewport?.offsetTop ?? 0;
  const viewHeight = viewport?.height ?? window.innerHeight;
  const viewBottom = viewTop + viewHeight;
  const bounds = controls.map(control => control.getBoundingClientRect());
  let top = Math.min(...bounds.map(rect => rect.top));
  let bottom = Math.max(...bounds.map(rect => rect.bottom));
  // If all choices cannot fit together, reveal the first reachable control.
  if (bottom - top > viewHeight) {
    top = bounds[0].top;
    bottom = bounds[0].bottom;
  }
  const offset = top < viewTop ? Math.floor(top - viewTop) : Math.max(0, Math.ceil(bottom - viewBottom));
  if (offset) {
    const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    window.scrollBy({ top: offset, behavior: keyboard || reduceMotion ? "instant" : "smooth" });
  }
}
