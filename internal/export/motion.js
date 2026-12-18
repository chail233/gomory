// Animate the already laid out ECharts objects. Recomputing force positions
// while adding nodes would move the endpoints under the advancing edges.
function graphMotion(chart, byID) {
  const reduced = matchMedia('(prefers-reduced-motion: reduce)');
  const progress = new Map();
  let frame;
  let roots;

  // The traversal is undirected, independently of the arrows on the edges.
  function distances(nodes, roots) {
    const allowed = new Set(nodes);
    const depth = new Map();
    let max = 0;
    function visit(queue, start) {
      for (const n of queue) depth.set(n, start);
      for (let i = 0; i < queue.length; i++) {
        const n = queue[i];
        max = Math.max(max, depth.get(n));
        for (const next of n.neighbors) {
          if (!allowed.has(next) || depth.has(next)) continue;
          depth.set(next, depth.get(n) + 1);
          queue.push(next);
        }
      }
    }
    visit([...roots], 0);
    for (const n of nodes) {
      if (!depth.has(n)) visit([n], 1);
    }
    return {depth, max};
  }

  function paint(item, amount) {
    const {el, edge, reverse} = item;
    if (!amount) el.hide();
    else if (el.ignore) el.show();
    if (!edge) {
      const symbol = el.getSymbolPath();
      symbol.setStyle('opacity', amount);
      symbol.getTextContent()?.setStyle('opacity', amount);
      return;
    }
    // Clip from the nearer endpoint, so even incoming and parallel curved
    // edges grow away from the root without reversing their actual arrows.
    if (!amount || amount === 1) {
      if (el.getClipPath()) el.removeClipPath();
      return;
    }
    const {x1,y1,x2,y2} = el.getLinePath().shape;
    if (!el.getClipPath()) el.setClipPath(new echarts.graphic.Circle());
    el.getClipPath().setShape({
      cx: reverse ? x2 : x1, cy: reverse ? y2 : y1,
      r: amount * Math.hypot(x2-x1, y2-y1)
    });
  }

  function run(nodes, edges, mode, selectedEdge, done) {
    cancelAnimationFrame(frame);
    const closing = mode === 'focus' || mode === 'edge' || mode === 'collapse';
    const initial = mode === 'initial';
    if (initial) progress.clear();
    const {depth, max} = distances(nodes, roots);
    const model = chart.getModel().getSeriesByIndex(0);
    const data = model.getData(), lines = model.getEdgeData();
    const changes = [];
    function add(key, el, level, target, edge, reverse) {
      const from = progress.get(key) ?? 0;
      const item = {key, el, level, from, target, edge, reverse};
      if (from === target || reduced.matches) {
        paint(item, target);
        progress.set(key, target);
      } else changes.push(item);
    }
    nodes.forEach((n,i) => {
      const d = depth.get(n);
      // Disconnected components have their own animation start times, but
      // their first nodes are not neighbors of the selected entity.
      const target = !closing || d === 0 || (mode === 'focus' && roots[0].neighbors.has(n));
      add(n, data.getItemGraphicEl(i), d, Number(target), false, false);
    });
    edges.forEach((e,i) => {
      const a = depth.get(byID.get(e.from)), b = depth.get(byID.get(e.to));
      const target = !closing || (mode === 'focus' && Math.min(a,b) === 0)
        || e === selectedEdge;
      const level = a === b ? a + 0.35 : Math.min(a,b) + 0.22;
      add(e, lines.getItemGraphicEl(i), level, Number(target), true, b < a);
    });
    if (!changes.length) { done?.(); return; }

    // Bound total duration even for a long chain. Reverse the same timeline
    // on collapse, starting with the most distant leaves.
    const duration = initial ? Math.min(1750, 440 + max*230) : mode === 'collapse' ? 340 : closing ? 540 : 730;
    const start = performance.now();
    const tick = now => {
      const t = reduced.matches ? 1 : Math.min(1, Math.max(0, (now-start)/duration));
      for (const item of changes) {
        const width = Math.max(item.edge ? 0.94 : 0.8, max * 0.16);
        const delay = item.target ? item.level : max + 0.35 - item.level;
        const p = Math.max(0, Math.min(1, (t * (max + 0.35 + width) - delay) / width));
        const amount = t === 1 ? item.target : item.from + (item.target-item.from)*p*p*(3-2*p);
        if (progress.get(item.key) !== amount || now === start) {
          paint(item, amount);
          progress.set(item.key, amount);
        }
      }
      if (t < 1) frame = requestAnimationFrame(tick);
      else done?.();
    };
    tick(start);
    chart.getZr().refreshImmediately();
  }

  return {
    update(nodes, edges, selected, edge, seed) {
      if (seed || selected) roots = [seed || selected];
      else if (edge) roots = [byID.get(edge.from), byID.get(edge.to)];
      const mode = seed ? 'initial' : selected ? 'focus' : edge ? 'edge' : 'expand';
      run(nodes, edges, mode, edge);
    },
    collapse(nodes, edges, n, done) {
      roots = [n];
      run(nodes, edges, 'collapse', null, done);
    }
  };
}
