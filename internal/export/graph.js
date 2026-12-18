(() => {
  'use strict';
  const $ = id => document.getElementById(id);
  const {nodes, edges, exportedAt} = JSON.parse($('snapshot').textContent);
  const date = seconds => new Date(seconds * 1000).toLocaleString('zh-CN', {hour12: false});
  $('date').textContent = '快照  ' + date(exportedAt);
  $('nodeCount').textContent = nodes.length + ' 实体';
  $('edgeCount').textContent = edges.length + ' 关系';
  if (!nodes.length) {
    $('empty').hidden = false;
    $('finder').hidden = $('controls').hidden = document.querySelector('nav').hidden = true;
    return;
  }

  const byID = new Map(nodes.map(n => [n.id, n]));
  for (const n of nodes) {
    n.incoming = [];
    n.outgoing = [];
    n.neighbors = new Set();
  }
  for (const e of edges) {
    const a = byID.get(e.from), b = byID.get(e.to);
    a.outgoing.push(e);
    b.incoming.push(e);
    if (a !== b) {
      a.neighbors.add(b);
      b.neighbors.add(a);
    }
  }
  const degree = n => n.incoming.length + n.outgoing.length;
  const ranked = [...nodes].sort((a,b) => degree(b) - degree(a));
  const palette = ['#7963dd','#169b91','#4786d8','#dd8245','#cf618f','#789b41'];

  // Greedy modularity moves on the undirected, unweighted neighbor graph.
  // This only affects color. The directed edges retain their stored weights.
  function assignColors() {
    const volumes = nodes.map(n => n.neighbors.size);
    const total = volumes.reduce((a,b) => a+b, 0);
    nodes.forEach((n,i) => n.group = i);
    for (let pass = 0; pass < 10; pass++) {
      let changed = false;
      for (const n of ranked) {
        const size = n.neighbors.size;
        if (!size) continue;
        const counts = new Map([[n.group, 0]]);
        for (const other of n.neighbors) counts.set(other.group, (counts.get(other.group) || 0) + 1);
        volumes[n.group] -= size;
        let best = n.group, score = -Infinity;
        for (const [group, count] of counts) {
          const gain = count - size * volumes[group] / total;
          if (gain > score) { best = group; score = gain; }
        }
        changed ||= best !== n.group;
        volumes[best] += size;
        n.group = best;
      }
      if (!changed) break;
    }
    const colors = new Map();
    for (const n of ranked) {
      if (!colors.has(n.group)) colors.set(n.group, palette[colors.size % palette.length]);
      n.tint = degree(n) ? colors.get(n.group) : '#81859a';
    }
  }
  assignColors();
  const color = n => $('groups').checked ? n.tint : palette[0];
  const chart = echarts.init($('graph'));
  const motion = graphMotion(chart, byID);
  const model = () => chart.getModel().getSeriesByIndex(0);
  const zoom = () => model().coordinateSystem.getZoom();
  const mobile = () => chart.getWidth() <= 620;
  const roam = opts => chart.dispatchAction({type: 'graphRoam', seriesIndex: 0, ...opts});
  const search = $('search'), results = $('results'), panel = $('panel'), detail = $('detail');
  let visible, links, local, selected, relation, positions, labelCount;
  let frame, clickTimer, zoomTimer, camera;

  // For large graphs split the canvas between communities, then spread each
  // group over a disk. This keeps adjacent IDs from piling up on a single ring.
  function groupedPositions() {
    const groups = new Map();
    for (const n of visible) {
      const key = degree(n) ? n.group : 'isolated';
      if (!groups.has(key)) groups.set(key, []);
      groups.get(key).push(n);
    }
    const points = new Map();
    function place(parts, count, x, y, w, h) {
      if (parts.length === 1) {
        parts[0].sort((a,b) => degree(b)-degree(a)).forEach((n,i) => {
          const angle = i * Math.PI * (3 - Math.sqrt(5));
          const r = 0.46 * Math.sqrt(i / parts[0].length);
          points.set(n, [x + w*(0.5 + r*Math.cos(angle)), y + h*(0.5 + r*Math.sin(angle))]);
        });
        return;
      }
      let cut = 1, size = Math.sqrt(parts[0].length);
      while (size < count/2 && cut < parts.length-1) size += Math.sqrt(parts[cut++].length);
      const ratio = size / count;
      const dx = w > h ? w * ratio : 0, dy = w > h ? 0 : h * ratio;
      place(parts.slice(0,cut), size, x, y, dx || w, dy || h);
      place(parts.slice(cut), count-size, x+dx, y+dy, w-dx, h-dy);
    }
    const parts = [...groups.values()];
    place(parts, parts.reduce((sum, part) => sum + Math.sqrt(part.length), 0), 0, 0, chart.getWidth(), chart.getHeight());
    return visible.map(n => points.get(n));
  }

  // Solve only when changing graphs. Keep dragged positions across style updates.
  function layout(root = null, seed = root || ranked[0]) {
    local = root;
    visible = root ? [root, ...root.neighbors] : nodes;
    const ids = new Set(visible.map(n => n.id));
    links = root ? edges.filter(e => ids.has(e.from) && ids.has(e.to)) : edges;
    $('back').hidden = !root;
    $('nodeCount').textContent = visible.length + ' 实体';
    $('edgeCount').textContent = links.length + ' 关系';
    // Bound the quadratic cost of ECharts' force solver.
    if (visible.length > 500) {
      positions = groupedPositions();
      draw(true, seed);
      return;
    }
    chart.setOption({animation: false, series: [{
      type: 'graph', layout: 'force',
      force: {initLayout: 'circular', repulsion: 640, edgeLength: 140, gravity: 0.09, layoutAnimation: false},
      data: visible.map(n => ({id: n.id})),
      links: links.map(e => ({source: e.from, target: e.to}))
    }]}, true);
    const data = model().getData();
    positions = visible.map((_,i) => data.getItemLayout(i));
    // Orient the longer dimension along the viewport for small graphs.
    const span = axis => {
      const values = positions.map(p => p[axis]);
      return Math.max(...values) - Math.min(...values);
    };
    if ((span(0) > span(1)) !== (chart.getWidth() > chart.getHeight())) {
      positions = positions.map(([x,y]) => [y,-x]);
    }
    if (visible.length > 3 && span(0) && span(1)) {
      const aspect = (chart.getWidth() - 160) / Math.max(1, chart.getHeight() - 216);
      const stretch = Math.min(1.65, Math.max(0.65, aspect * span(1)/span(0)));
      positions = positions.map(([x,y]) => [x * stretch,y]);
    }
    draw(true, seed);
  }

  function labelBudget(scale = zoom()) {
    const area = chart.getWidth() * chart.getHeight() * scale ** 2;
    return Math.min(visible.length, Math.max(5, Math.floor(area / 25500)));
  }
  function draw(fresh = false, seed) {
    if (!fresh) {
      const data = model().getData();
      positions = visible.map((_,i) => data.getItemLayout(i));
    }
    labelCount = labelBudget(fresh ? 1 : zoom());
    const important = new Set((local ? [...visible].sort((a,b) => degree(b)-degree(a)) : ranked).slice(0,labelCount));
    const dense = visible.length > 100;
    const data = visible.map((n,i) => {
      const active = n === selected || (relation && (n.id === relation.from || n.id === relation.to));
      const near = active || selected?.neighbors.has(n);
      const tint = color(n);
      const size = (dense ? 4 : 8) + Math.min(18, Math.sqrt(degree(n)) * (dense ? 2 : 5));
      return {
        id: n.id, name: n.entity, x: positions[i][0], y: positions[i][1],
        symbolSize: size + (active ? 4 : 0),
        itemStyle: {color: tint, opacity: 1, borderWidth: active ? 5 : dense ? 0 : 1.5,
          borderColor: active ? tint + '40' : '#ffffff', shadowColor: tint + '40', shadowBlur: active ? 16 : dense ? 0 : 5},
        label: {show: !!(near || ($('labels').checked && important.has(n))),
          fontSize: active ? 15 : degree(n) > 2 ? 14 : 12, color: active ? '#211f37' : '#3d4055'}
      };
    });
    const graphEdges = links.map(e => {
      const active = relation === e || (selected && (selected.id === e.from || selected.id === e.to));
      const dim = (selected || relation) && !active;
      const show = !!(active || (!dim && $('relations').checked));
      return {
        id: e.id, source: e.from, target: e.to, name: e.relation,
        symbol: ['none', show ? 'arrow' : 'none'], label: {show},
        lineStyle: {color: active ? '#7362be' : '#9298b2',
          width: 0.7 + e.weight * 1.25, opacity: active ? 0.94 : 0.4 + e.weight * 0.4}
      };
    });
    const side = mobile() ? 48 : 96;
    chart.setOption({animation: false, series: [{
      type: 'graph', layout: 'none', preserveAspect: 'contain', left: side, right: side, top: 108, bottom: 108,
      data, links: graphEdges, draggable: true, roam: true, scaleLimit: {min: 0.1, max: 12},
      nodeScaleRatio: 0.22, autoCurveness: true, edgeSymbolSize: [0, 7],
      label: {position: 'bottom', distance: 7, width: mobile() ? 86 : 154, overflow: 'truncate',
        fontFamily: 'Segoe UI, Microsoft YaHei, sans-serif', textBorderWidth: 4, textBorderColor: '#fafbfe'},
      edgeLabel: {formatter: p => p.data.name, fontSize: 12, color: '#483585', backgroundColor: '#f4f2ff',
        padding: [3,5], borderRadius: 4},
      emphasis: {focus: 'adjacency', label: {show: true}, edgeLabel: {show: true},
        itemStyle: {opacity: 1}, lineStyle: {color: '#6853c2', opacity: 1}},
      blur: {itemStyle: {opacity: 0.16}, lineStyle: {opacity: 0.07}}
    }]}, fresh);
    motion.update(visible, links, selected, relation, seed);
    updateScale();
  }
  function updateScale() {
    $('scale').textContent = Math.round(zoom()*100) + '%';
  }
  chart.on('graphroam', e => {
    if (!e.zoom) return;
    updateScale();
    clearTimeout(zoomTimer);
    zoomTimer = setTimeout(() => { if (labelCount !== labelBudget()) draw(); }, 140);
  });
  $('minus').onclick = () => roam({zoom: 0.8, originX: chart.getWidth()/2, originY: chart.getHeight()/2});
  $('plus').onclick = () => roam({zoom: 1.25, originX: chart.getWidth()/2, originY: chart.getHeight()/2});

  function focus(n) {
    const target = Math.max(zoom(), Math.min(3, Math.sqrt(visible.length / 16)));
    moveCamera(positions[visible.indexOf(n)], target, mobile() ? 0 : panel.offsetWidth, mobile() ? panel.offsetHeight : 0);
  }
  function moveCamera(point, target, right = 0, bottom = 0) {
    cancelAnimationFrame(frame);
    const [x,y] = chart.convertToPixel({seriesIndex: 0}, point);
    const dx = (chart.getWidth() - right)/2 - x;
    const dy = (chart.getHeight() - bottom)/2 - y;
    const initial = zoom();
    const start = performance.now();
    const instant = matchMedia('(prefers-reduced-motion: reduce)').matches;
    let last = 0;
    function tick(now) {
      const t = instant ? 1 : Math.min(1, Math.max(0, (now-start)/290));
      const progress = 1 - (1-t)**3;
      roam({dx: dx*(progress-last), dy: dy*(progress-last)});
      if (target !== initial) {
        roam({zoom: (initial + (target-initial)*progress)/zoom(),
          originX: x + dx*progress, originY: y + dy*progress});
      }
      last = progress;
      if (t < 1) frame = requestAnimationFrame(tick);
    }
    frame = requestAnimationFrame(tick);
  }

  function element(tag, text, className = '') {
    const el = document.createElement(tag);
    el.textContent = text;
    el.className = className;
    return el;
  }
  function dot(n) {
    const icon = element('i', '', 'dot');
    icon.style.setProperty('--dot', color(n));
    return icon;
  }
  function row(n, hint, action) {
    const button = element('button', '', 'row');
    const name = element('span', n.entity);
    if (hint) name.append(element('small', hint));
    button.append(dot(n), name);
    button.onclick = action;
    return button;
  }
  function dismissMenus() {
    results.hidden = $('options').hidden = $('guide').hidden = true;
    $('settings').setAttribute('aria-expanded','false');
    $('help').setAttribute('aria-expanded','false');
  }
  function clearSelection() {
    cancelAnimationFrame(frame);
    clearTimeout(clickTimer);
    clearTimeout(zoomTimer);
    panel.hidden = true;
    selected = relation = null;
    camera = null;
    detail.replaceChildren();
  }
  function reset() {
    clearSelection();
    dismissMenus();
    search.value = '';
    layout(null, local || ranked[0]);
  }
  function returnToGraph() {
    if (!local) return reset();
    clearSelection();
    motion.collapse(visible, links, local, reset);
  }
  function show(title, caption, n) {
    camera ??= {center: model().coordinateSystem.getCenter(), zoom: zoom()};
    dismissMenus();
    search.blur();
    search.value = '';
    panel.hidden = false;
    panel.scrollTop = 0;
    const heading = element('h2', title);
    if (n) heading.prepend(dot(n));
    detail.replaceChildren(element('h3', caption), heading);
  }
  function neighborhood(n) {
    clearSelection();
    dismissMenus();
    motion.collapse(visible, links, n, () => layout(n));
  }
  function node(n, locate = true) {
    clearTimeout(clickTimer);
    if (!visible.includes(n)) reset();
    selected = n;
    relation = null;
    show(n.entity, '实体  /  #' + n.id, n);
    if (n.aliases.length) detail.append(element('p', '别名 · ' + n.aliases.join('、')));
    const button = element('button', '查看一层邻居');
    button.id = 'local';
    button.onclick = () => neighborhood(n);
    if (n.neighbors.size) detail.append(button);
    detail.append(element('h3', '关联记忆   ·   出边 ' + n.outgoing.length + '   /   入边 ' + n.incoming.length));
    if (!degree(n)) detail.append(element('p', '暂无关联关系'));
    for (const e of [...n.outgoing, ...n.incoming]) {
      const out = e.from === n.id;
      const other = byID.get(out ? e.to : e.from);
      const item = row(other, (out ? '→  ' : '←  ') + e.relation, () => edge(e));
      const value = Math.round(e.weight * 100) + '%';
      const weight = element('span', value, 'weight');
      weight.style.setProperty('--value', value);
      weight.append(element('i',''));
      item.append(weight);
      detail.append(item);
    }
    draw();
    if (locate) focus(n);
  }
  function edge(e) {
    clearTimeout(clickTimer);
    if (!links.includes(e)) reset();
    cancelAnimationFrame(frame);
    selected = null;
    relation = e;
    show(e.relation, '关系  /  #' + e.id);
    const from = byID.get(e.from), to = byID.get(e.to);
    detail.append(row(from, '起点', () => node(from)), row(to, '终点', () => node(to)),
      element('h3', '存储权重'), element('b', String(e.weight)),
      element('h3', '关系更新时间'), element('span', date(e.updatedAt)),
      element('h3', '权重更新时间'), element('span', date(e.weightUpdatedAt)));
    draw();
  }

  let cursor;
  function list() {
    dismissMenus();
    const q = search.value.trim().toLowerCase();
    const matches = ranked.filter(n => [n.entity, ...n.aliases].some(name => name.toLowerCase().includes(q)));
    results.replaceChildren(element('h3', (q ? '搜索结果' : '实体索引') + ' · ' + matches.length));
    for (const n of matches) {
      const item = row(n, q ? n.aliases.join('、') : '', () => node(n));
      item.append(element('small', degree(n) + ' 连接'));
      results.append(item);
    }
    if (!matches.length) results.append(element('p', '没有匹配的实体或别名'));
    cursor = 0;
    results.hidden = false;
    results.scrollTop = 0;
  }
  search.onfocus = search.oninput = list;
  search.onclick = () => { if (results.hidden) list(); };
  search.onkeydown = e => {
    if (e.isComposing) return;
    const items = results.querySelectorAll('button');
    if (e.key === 'Enter') items[cursor]?.click();
    if (items.length && ['ArrowUp','ArrowDown'].includes(e.key)) {
      e.preventDefault();
      items[cursor].classList.remove('active');
      cursor = (cursor + (e.key === 'ArrowUp' ? -1 : 1) + items.length) % items.length;
      items[cursor].classList.add('active');
      items[cursor].scrollIntoView({block: 'nearest'});
    }
  };
  for (const [trigger, popup] of [['settings','options'],['help','guide']]) {
    $(trigger).onclick = () => {
      const open = $(popup).hidden;
      dismissMenus();
      $(popup).hidden = !open;
      $(trigger).setAttribute('aria-expanded', String(open));
    };
  }
  $('options').onchange = () => {
    if (selected) node(selected, false);
    else if (relation) edge(relation);
    else draw();
    $('options').hidden = false;
    $('settings').setAttribute('aria-expanded','true');
  };
  document.addEventListener('pointerdown', e => {
    if (!e.target.closest('#finder,nav,.popover')) dismissMenus();
    if (e.target.closest('#graph')) cancelAnimationFrame(frame);
  });
  document.addEventListener('keydown', e => {
    if (e.isComposing) return;
    if (e.key === '/' && e.target !== search && !e.ctrlKey && !e.metaKey) {
      e.preventDefault();
      search.focus();
    }
    if (e.key === 'Escape') {
      if (!results.hidden || !$('options').hidden || !$('guide').hidden) {
        search.blur();
        search.value = '';
        dismissMenus();
      } else if (!panel.hidden) $('close').click();
      else if (local) returnToGraph();
    }
  });
  $('back').onclick = $('reset').onclick = returnToGraph;
  $('close').onclick = () => {
    const previous = camera;
    clearSelection();
    draw();
    if (previous) moveCamera(previous.center, previous.zoom);
  };
  chart.on('click', p => {
    clearTimeout(clickTimer);
    if (p.dataType === 'edge') edge(links[p.dataIndex]);
    // Allow the second click to arrive before panning away from the pointer.
    if (p.dataType === 'node') {
      const n = visible[p.dataIndex];
      node(n, false);
      clickTimer = setTimeout(() => focus(n), 260);
    }
  });
  chart.on('dblclick', p => {
    if (p.dataType === 'node') neighborhood(visible[p.dataIndex]);
  });
  chart.getZr().on('click', e => { if (!e.target && !panel.hidden) $('close').click(); });
  layout();
  new ResizeObserver(() => {
    if (chart.getWidth() === $('graph').clientWidth && chart.getHeight() === $('graph').clientHeight) return;
    chart.resize();
    draw();
    if (selected) focus(selected);
  }).observe($('graph'));
})();
