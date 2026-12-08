// Run in the prepared document so clipping, hit testing and scroll containers use the
// browser's layout engine. Probes only scroll; they never click or alter the fixture.
export async function auditGeometry(page) {
  return page.evaluate(measureGeometry);
}

function measureGeometry() {
  const tolerance = 2; // CSS pixels; ignore borders and fractional layout rounding.
  const root = document.documentElement;
  const pageScroller = document.scrollingElement;
  const viewport = { left: 0, top: 0, right: root.clientWidth, bottom: root.clientHeight };
  const dialogs = [...document.querySelectorAll('dialog:modal')];
  const modal = document.activeElement?.closest('dialog:modal') || dialogs.at(-1);
  // The open disclosure deliberately covers some lobby controls; the closed
  // lobby case measures those separately.
  const scope = modal || document.querySelector('#player-settings:not([hidden])')?.parentElement || document.body;
  const findings = [];
  const metrics = {
    viewport: { width: viewport.right, height: viewport.bottom },
    documentWidth: pageScroller.scrollWidth,
    modal: modal?.getAttribute('aria-label') || modal?.className || null,
    touch: navigator.maxTouchPoints > 0,
    controls: 0, sourceGroups: 0, placementTargets: 0, sourceCopies: 0,
    smallestSource: null, smallestPlacement: null, scrollProbes: 0, textRuns: 0, boardPieces: 0,
  };
  const describe = el => {
    if (!el) return 'viewport';
    if (el === root || el === document.body) return el.localName;
    const name = el.getAttribute('aria-label') || el.getAttribute('name') || el.textContent.trim().replace(/\s+/g, ' ');
    const selector = el.id ? '#' + el.id : el.localName + [...el.classList].slice(0, 2).map(c => '.' + c).join('');
    return selector + (name ? ' · ' + name.slice(0, 75) : '');
  };
  const round = n => Math.round(n * 10) / 10;
  const box = r => [r.left, r.top, r.right, r.bottom].map(round);
  const intersect = (a, b) => ({
    left: Math.max(a.left, b.left), top: Math.max(a.top, b.top),
    right: Math.min(a.right, b.right), bottom: Math.min(a.bottom, b.bottom),
  });
  const width = r => Math.max(0, r.right - r.left);
  const height = r => Math.max(0, r.bottom - r.top);
  const add = (check, el, message, details, severity = 'fail') =>
    findings.push({ check, severity, element: describe(el), message, details });
  const styleCache = new Map();
  function style(el) {
    if (!styleCache.has(el)) styleCache.set(el, getComputedStyle(el));
    return styleCache.get(el);
  }
  function rendered(el) {
    // A closed disclosure can return rectangles for content the browser does not paint.
    for (let disclosure = el.parentElement?.closest('details:not([open])'); disclosure;
      disclosure = disclosure.parentElement?.closest('details:not([open])')) {
      if (!disclosure.querySelector(':scope > summary')?.contains(el)) return false;
    }
    return !el.closest('[hidden], [inert], .sr-only, .draft-sizer') &&
      style(el).visibility === 'visible' && el.getClientRects().length > 0;
  }
  const scrollable = overflow => ['auto', 'scroll', 'overlay'].includes(overflow);
  function inside(el) {
    const rect = el.getBoundingClientRect();
    const left = rect.left + el.clientLeft, top = rect.top + el.clientTop;
    return { left, top, right: left + el.clientWidth, bottom: top + el.clientHeight };
  }

  if (metrics.documentWidth > viewport.right + tolerance) {
    const offenders = [...document.body.querySelectorAll('h1,h2,main,section,header,nav,a,button,fieldset,table,div')]
      .filter(el => rendered(el) && (el.getBoundingClientRect().right > viewport.right + tolerance || el.scrollWidth > el.clientWidth + tolerance))
      .slice(0, 8).map(el => ({ element: describe(el), bounds: box(el.getBoundingClientRect()), scrollWidth: el.scrollWidth }));
    add('page-overflow', root, 'The document is wider than the layout viewport.',
      { viewportWidth: viewport.right, documentWidth: metrics.documentWidth, offenders });
  }
  if (modal) {
    const rect = modal.getBoundingClientRect();
    if (rect.left < -tolerance || rect.top < -tolerance || rect.right > viewport.right + tolerance || rect.bottom > viewport.bottom + tolerance) {
      add('modal-viewport', modal, 'The open dialog extends beyond the viewport.', { bounds: box(rect), viewport: box(viewport) });
    }
    if (modal.scrollWidth > modal.clientWidth + tolerance) {
      add('modal-overflow', modal, 'The open dialog has horizontal content overflow.',
        { scrollWidth: modal.scrollWidth, clientWidth: modal.clientWidth });
    }
  }

  const groups = new Map();
  const actionFor = new Map();
  const hiddenMoves = new Map();
  const candidates = scope.querySelectorAll('button, a[href], input:not([type="hidden"]), select, textarea, summary, [role="button"], [role="switch"], [role="tab"]');
  for (const control of candidates) {
    if (control.matches(':disabled, [aria-disabled="true"]')) continue;
    const source = control.matches('button.tile-group[data-source][data-color]');
    const placement = control.matches('button[data-row]');
    const key = source ? 'source:' + control.dataset.source + ':' + control.dataset.color : control;
    if (!rendered(control)) {
      if (source || placement) hiddenMoves.set(key, control);
      continue;
    }
    const checkable = control.matches('input[type="radio"],input[type="checkbox"]');
    const target = (checkable && [...control.labels].find(rendered)) || control;
    if (!groups.has(key)) groups.set(key, { targets: [], source, placement });
    groups.get(key).targets.push(target);
    actionFor.set(target, key);
    actionFor.set(control, key);
    if (source) metrics.sourceCopies++;
  }
  for (const [key, control] of hiddenMoves) {
    if (!groups.has(key)) add('control-hidden', control, 'An enabled move has no rendered target.', {});
  }
  metrics.controls = groups.size;
  const clipCache = new Map();
  function clips(target) {
    if (!clipCache.has(target)) {
      const list = [];
      for (let el = target.parentElement; el && el !== root; el = el.parentElement) {
        // A top-layer dialog escapes its document ancestors.
        if (modal && !modal.contains(el)) break;
        const { overflowX, overflowY } = style(el);
        if (overflowX !== 'visible' || overflowY !== 'visible') list.push({ el, overflowX, overflowY });
      }
      clipCache.set(target, list);
    }
    return clipCache.get(target);
  }
  const paintRects = new Map();
  function fragments(target) {
    if (paintRects.has(target)) return paintRects.get(target);
    const clip = { ...viewport };
    for (const { el, overflowX, overflowY } of clips(target)) {
      const bounds = inside(el);
      if (overflowX !== 'visible') { clip.left = Math.max(clip.left, bounds.left); clip.right = Math.min(clip.right, bounds.right); }
      if (overflowY !== 'visible') { clip.top = Math.max(clip.top, bounds.top); clip.bottom = Math.min(clip.bottom, bounds.bottom); }
    }
    // A wrapped inline action has one painted box per line. Its bounding rectangle
    // also contains whitespace belonging to the paragraph and adjacent links.
    const boxes = [...target.getClientRects()].filter(rect => rect.width && rect.height);
    if (!boxes.length) boxes.push(target.getBoundingClientRect());
    const result = boxes.map(rect => ({ rect, visible: intersect(rect, clip) }));
    paintRects.set(target, result);
    return result;
  }
  const originalScroll = new Map();
  function move(el, left, top) {
    if (Math.abs(left - el.scrollLeft) < 1 && Math.abs(top - el.scrollTop) < 1) return;
    if (!originalScroll.has(el)) originalScroll.set(el, [el.scrollLeft, el.scrollTop]);
    el.scrollTo({ left, top, behavior: 'instant' });
    paintRects.clear();
  }
  function reveal(target, index, fraction) {
    metrics.scrollProbes++;
    const items = clips(target).filter(({ overflowX, overflowY }) => scrollable(overflowX) || scrollable(overflowY));
    if (!modal) items.push({ el: pageScroller, overflowX: 'visible', overflowY: 'auto' });
    for (const { el, overflowX, overflowY } of items) {
      const bounds = el === pageScroller ? viewport : inside(el);
      const { rect } = fragments(target)[index];
      const dx = scrollable(overflowX) && el.scrollWidth > el.clientWidth
        ? (rect.left + rect.right - bounds.left - bounds.right) / 2 : 0;
      const dy = scrollable(overflowY) && el.scrollHeight > el.clientHeight
        ? (rect.top + rect.bottom) / 2 - (bounds.top + fraction * height(bounds)) : 0;
      if (dx || dy) move(el, el.scrollLeft + dx, el.scrollTop + dy);
    }
  }
  function actionAt(x, y) {
    const hit = document.elementFromPoint(x, y);
    for (let el = hit; el; el = el.parentElement) if (actionFor.has(el)) return { key: actionFor.get(el), hit };
    return { hit };
  }
  function probe(target, key, index) {
    const { rect, visible } = fragments(target)[index];
    let hits = 0, centerHit = false;
    const blockers = new Set();
    if (width(visible) >= 1 && height(visible) >= 1) {
      for (const x of [.2, .5, .8]) for (const y of [.2, .5, .8]) {
        const { key: hitKey, hit } = actionAt(visible.left + x * width(visible), visible.top + y * height(visible));
        if (hitKey === key) {
          hits++;
          if (x === .5 && y === .5) centerHit = true;
        } else blockers.add(describe(hit));
      }
    }
    // A tall option may need several scroll positions to read. A normal-sized tile,
    // row or button should fit in its scrollport at some position.
    const scrollHeights = clips(target).filter(({ overflowY }) => scrollable(overflowY)).map(({ el }) => el.clientHeight);
    const expectedHeight = Math.min(rect.height, viewport.bottom, ...scrollHeights);
    const clipped = rect.width - width(visible) > tolerance || expectedHeight - height(visible) > tolerance;
    const overlaps = [];
    if (hits > 0) {
      for (const [other, otherKey] of actionFor) {
        if (otherKey === key || target.contains(other) || other.contains(target)) continue;
        for (const piece of fragments(other)) {
          const region = intersect(visible, piece.visible);
          if (width(region) <= tolerance || height(region) <= tolerance) continue;
          const hit = actionAt((region.left + region.right) / 2, (region.top + region.bottom) / 2);
          if (hit.key === key || hit.key === otherKey) {
            overlaps.push({ other: describe(other), region: box(region), otherKey });
            break;
          }
        }
      }
    }
    return { rect, visible, hits, centerHit, clipped, overlaps, blockers: [...blockers] };
  }
  function bestScrollPosition(target, key, index) {
    let best, bestScore = Infinity;
    for (const position of [null, .5, .23, .77]) {
      if (position !== null) reveal(target, index, position);
      const sample = probe(target, key, index);
      const score = (!sample.centerHit || sample.hits < 7 ? 100 : 0) + (sample.clipped ? 10 : 0) + sample.overlaps.length + (9 - sample.hits) / 10;
      if (score < bestScore) { best = sample; bestScore = score; }
      if (!score) break;
    }
    return { sample: best, score: bestScore };
  }
  const overlapPairs = new Map();
  try {
    for (const [key, group] of groups) {
      if (group.source) metrics.sourceGroups++;
      if (group.placement) metrics.placementTargets++;
      let bestPieces, bestTarget, bestScore = Infinity;
      for (const target of group.targets) {
        // Every painted piece must work, but equivalent copies of one tile group
        // can provide alternative targets for that same move.
        const pieces = fragments(target).map((_, index) => bestScrollPosition(target, key, index));
        const worstScore = Math.max(...pieces.map(piece => piece.score));
        if (worstScore < bestScore) {
          bestPieces = pieces.map(piece => piece.sample);
          bestTarget = target;
          bestScore = worstScore;
        }
        if (!bestScore) break;
      }
      for (const [index, best] of bestPieces.entries()) {
        const details = { bounds: box(best.rect), visible: box(best.visible), clearSamples: best.hits, samples: 9,
          centerHit: best.centerHit, blockers: best.blockers, equivalentTargets: group.targets.length };
        if (bestPieces.length > 1) Object.assign(details, { fragment: index + 1, fragments: bestPieces.length });
        if (!best.centerHit || best.hits < 7) add('control-covered', bestTarget, 'The center or more than two of nine sampled points cannot reach this action after scrolling.', details);
        if (best.clipped) add('control-clipped', bestTarget, 'The control remains clipped after scrolling its available scrollports.', details);
        for (const { other, region, otherKey } of best.overlaps) {
          if (overlapPairs.get(otherKey)?.has(key) || overlapPairs.get(key)?.has(otherKey)) continue;
          if (!overlapPairs.has(key)) overlapPairs.set(key, new Set());
          overlapPairs.get(key).add(otherKey);
          add('control-overlap', bestTarget, 'Two different actions share a painted hit area.', { other, region });
        }
      }
      const metric = group.source ? 'smallestSource' : group.placement ? 'smallestPlacement' : null;
      if (metric) {
        const rect = bestTarget.getBoundingClientRect();
        const size = { width: round(rect.width), height: round(rect.height), element: describe(bestTarget) };
        if (!metrics[metric] || size.width * size.height < metrics[metric].width * metrics[metric].height) metrics[metric] = size;
      }
    }
  } finally {
    for (const [el, [left, top]] of originalScroll) el.scrollTo({ left, top, behavior: 'instant' });
    paintRects.clear();
  }

  // Miniatures are informational. Check the geometry of their art inside the board
  // independently of interactive target sizes; compact artwork has no minimum size.
  for (const board of scope.querySelectorAll('.player-board, .history-position')) {
    if (!rendered(board)) continue;
    const bounds = board.getBoundingClientRect(), clippedPieces = [];
    const pieces = board.querySelectorAll('.pattern-row .ceramic, .row-note, .line-number, .wall-row > span, .history-piece, .history-line-number');
    for (const piece of pieces) {
      if (!rendered(piece)) continue;
      metrics.boardPieces++;
      const r = piece.getBoundingClientRect();
      if (r.left < bounds.left - tolerance || r.right > bounds.right + tolerance) {
        clippedPieces.push({ element: describe(piece), bounds: box(r) });
      }
    }
    if (clippedPieces.length) add('board-content-outside', board, 'Board spaces or line labels extend beyond their board.',
      { bounds: box(bounds), count: clippedPieces.length, examples: clippedPieces.slice(0, 4) });
  }

  const labels = 'h1,h2,h3,legend,.entry-create-title,.entry-create-copy,.entry-choice-text,.opponent-label,.points,.seat-name,.computer-difficulty label,.history-board-back,.turn';
  const labelRects = new Map();
  for (const label of scope.querySelectorAll(labels)) {
    if (!rendered(label)) continue;
    const walker = document.createTreeWalker(label, NodeFilter.SHOW_TEXT);
    let node, issue;
    while ((node = walker.nextNode()) && !issue) {
      const parent = node.parentElement;
      if (!node.textContent.trim() || !rendered(parent)) continue;
      // A named control or heading may deliberately truncate its value with ellipsis.
      const constraints = [];
      let ellipsis = false;
      for (let el = parent; el && el !== root; el = el.parentElement) {
        const css = style(el);
        if (css.textOverflow === 'ellipsis' && css.overflowX !== 'visible') { ellipsis = true; break; }
        if (scrollable(css.overflowX) && el.scrollWidth > el.clientWidth + tolerance) break;
        if (css.overflowX === 'hidden' || css.overflowX === 'clip') constraints.push({ el, bounds: inside(el) });
        if (el === scope || el === document.body) { constraints.push({ el: root, bounds: viewport }); break; }
      }
      if (ellipsis) continue;
      const range = document.createRange();
      range.selectNodeContents(node);
      for (const r of range.getClientRects()) {
        if (r.width < 1) continue;
        metrics.textRuns++;
        if (!labelRects.has(label)) labelRects.set(label, []);
        labelRects.get(label).push(r);
        const loss = constraints.find(({ bounds }) => r.left < bounds.left - tolerance || r.right > bounds.right + tolerance);
        if (loss) {
          issue = { text: node.textContent.trim().slice(0, 80), textBounds: box(r), container: describe(loss.el), containerBounds: box(loss.bounds) };
          break;
        }
      }
    }
    if (issue) add('text-clipped', label, 'Visible label text extends beyond its horizontal clipping boundary.', issue);
  }
  for (const table of scope.querySelectorAll('.finished-table')) {
    const results = table.querySelector('.results');
    const recap = table.querySelector('.compact-recap');
    if (!results || !recap || !rendered(results) || !rendered(recap)) continue;
    const region = intersect(results.getBoundingClientRect(), recap.getBoundingClientRect());
    if (width(region) > tolerance && height(region) > tolerance) {
      add('results-recap-overlap', recap, 'The last-draft recap overlaps the results card.',
        { other: describe(results), region: box(region) });
    }
  }
  for (const header of scope.querySelectorAll('.board-header, .game-heading')) {
    const labels = [...header.querySelectorAll('h1, h2, .opponent-label, .points, .turn')];
    for (let a = 0; a < labels.length; a++) for (let b = a + 1; b < labels.length; b++) {
      let overlap;
      for (const left of labelRects.get(labels[a]) || []) {
        for (const right of labelRects.get(labels[b]) || []) {
          const area = intersect(left, right);
          // Text ranges include font ascent/descent, even between adjacent lines.
          if (width(area) > tolerance && height(area) > .4 * Math.min(left.height, right.height)) overlap = area;
        }
      }
      if (overlap) add('board-label-overlap', labels[a], 'Board heading, player or score text overlaps another label.',
        { other: describe(labels[b]), region: box(overlap) });
    }
  }
  return { findings, metrics };
}
