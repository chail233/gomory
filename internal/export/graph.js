(() => {
  'use strict';
  const $ = id => document.getElementById(id);
  const {nodes, edges, exportedAt} = JSON.parse($('snapshot').textContent);
  const date = seconds => new Date(seconds * 1000).toLocaleString('zh-CN', {hour12: false});
  $('date').textContent = '快照  ' + date(exportedAt);
  $('counts').textContent = nodes.length + ' 实体  ·  ' + edges.length + ' 关系';
  if (!nodes.length) {
    $('empty').hidden = false;
    $('search').disabled = true;
    for (const id of ['legend', 'controls']) $(id).style.display = 'none';
    return;
  }

  const byID = new Map(nodes.map((n, index) => [n.id, {...n, index, incoming: [], outgoing: []}]));
  for (const e of edges) {
    byID.get(e.from).outgoing.push(e);
    byID.get(e.to).incoming.push(e);
  }
  const degree = n => n.incoming.length + n.outgoing.length;
  const ranked = [...byID.values()].sort((a,b) => degree(b) - degree(a));
  const color = n => degree(n) === 0 ? '#97a4ba' : degree(n) === 1 ? '#80afff' : '#64e0c0';
  const chart = echarts.init($('graph'));
  // ECharts' force solver compares every pair of nodes on each iteration.
  const large = nodes.length > 500;
  const series = {
    type: 'graph', roam: true, draggable: true, scaleLimit: {min: 0.08, max: 10},
    layout: large ? 'circular' : 'force',
    force: {initLayout: 'circular', repulsion: 620, edgeLength: 145, gravity: 0.09, layoutAnimation: false},
    data: [...byID.values()].map(n => ({
      id: n.id, name: n.entity, symbolSize: large ? 6 : 18 + Math.min(38, 7 * Math.sqrt(degree(n))),
      itemStyle: {color: color(n), shadowColor: color(n) + '55', shadowBlur: 14, borderColor: '#e6faff', borderWidth: 1}
    })),
    label: {show: !large, position: 'bottom', distance: 7, color: '#eef5ff', fontSize: 14,
      width: 140, overflow: 'truncate', textBorderWidth: 4, textBorderColor: '#09101d'},
    links: edges.map(e => ({
      id: e.id, source: e.from, target: e.to, name: e.relation,
      lineStyle: {width: 1 + 3 * e.weight, opacity: 0.42 + 0.58 * e.weight, color: '#8eb4db'}
    })),
    autoCurveness: true, edgeSymbol: ['none', 'arrow'], edgeSymbolSize: [0, 9],
    edgeLabel: {show: true, formatter: p => p.data.name, color: '#c5d5ea', fontSize: 12,
      backgroundColor: '#09101d', padding: [3, 5], borderRadius: 4},
    emphasis: {focus: 'adjacency', label: {show: true}, edgeLabel: {show: true},
      lineStyle: {color: '#69e2c2', opacity: 1}},
    blur: {itemStyle: {opacity: 0.18}, lineStyle: {opacity: 0.08}}
  };
  // Solve once, then fit the result and let dragged nodes stay where released.
  chart.setOption({animation: false, series: [series]});
  const layout = chart.getModel().getSeriesByIndex(0).getData();
  series.data.forEach((item, index) => {
    [item.x, item.y] = layout.getItemLayout(index);
  });
  Object.assign(series, {layout: 'none', preserveAspect: 'contain', left: 76, right: 76, top: 78, bottom: 92});
  function draw() {
    series.edgeLabel.show = !large;
    chart.setOption({
      baseOption: {animation: false, series: [series]},
      media: [
        {query: {maxWidth: 500}, option: {series: [{left: 44, right: 44, edgeLabel: {show: false}}]}},
        {option: {series: [{left: 76, right: 76, edgeLabel: {show: !large}}]}}
      ]
    }, true);
  }
  draw();
  new ResizeObserver(() => chart.resize()).observe($('graph'));
  const roam = opts => chart.dispatchAction({type: 'graphRoam', seriesIndex: 0, ...opts});
  function zoom(factor) {
    roam({zoom: factor, originX: chart.getWidth()/2, originY: chart.getHeight()/2});
  }
  $('minus').onclick = () => zoom(0.8);
  $('plus').onclick = () => zoom(1.25);
  function center(n) {
    const point = chart.getModel().getSeriesByIndex(0).getData().getItemLayout(n.index);
    const [x,y] = chart.convertToPixel({seriesIndex: 0}, point);
    roam({dx: chart.getWidth()/2 - x, dy: chart.getHeight()/2 - y});
  }

  const panel = $('panel');
  const search = $('search');
  function element(tag, text, className = '') {
    const el = document.createElement(tag);
    el.textContent = text;
    el.className = className;
    return el;
  }
  function row(text, hint, action, dot) {
    const button = element('button', '', 'row');
    if (dot) {
      const icon = element('i', '', 'dot');
      icon.style.backgroundColor = dot;
      button.append(icon);
    }
    button.append(element('span', text), element('small', hint));
    button.onclick = action;
    panel.append(button);
  }
  function clear() {
    panel.replaceChildren();
    panel.scrollTop = 0;
    chart.dispatchAction({type: 'downplay', seriesIndex: 0});
  }
  function list() {
    clear();
    const q = search.value.trim().toLowerCase();
    const matches = ranked.filter(n => [n.entity, ...n.aliases].some(name => name.toLowerCase().includes(q)));
    panel.append(element('h3', (q ? '搜索结果' : '实体索引') + ' · ' + matches.length));
    for (const n of matches) row(n.entity, degree(n) + ' 连接', () => node(n, true), color(n));
    if (!matches.length) panel.append(element('p', '没有匹配的实体或别名'));
  }
  function detail(title, caption) {
    clear();
    const back = element('button', '← 返回列表', 'back');
    back.onclick = list;
    panel.append(back, element('h3', caption), element('h2', title));
  }
  function node(n, locate) {
    detail(n.entity, '实体  #' + n.id);
    if (locate) center(n);
    chart.dispatchAction({type: 'highlight', seriesIndex: 0, dataIndex: n.index});
    if (n.aliases.length) panel.append(element('p', '别名 · ' + n.aliases.join('、')));
    panel.append(element('h3', '出边 ' + n.outgoing.length + '  ·  入边 ' + n.incoming.length));
    if (!degree(n)) panel.append(element('p', '暂无关联关系'));
    for (const e of n.outgoing) row(e.relation + ' → ' + byID.get(e.to).entity, e.weight.toFixed(2), () => edge(e));
    for (const e of n.incoming) row(byID.get(e.from).entity + ' → ' + e.relation, e.weight.toFixed(2), () => edge(e));
  }
  function edge(e) {
    detail(e.relation, '关系  #' + e.id);
    const from = byID.get(e.from), to = byID.get(e.to);
    row(from.entity, '起点', () => node(from, true), color(from));
    row(to.entity, '终点', () => node(to, true), color(to));
    panel.append(element('h3', '存储权重'), element('b', String(e.weight)),
      element('h3', '关系更新时间'), element('span', date(e.updatedAt)),
      element('h3', '权重更新时间'), element('span', date(e.weightUpdatedAt)));
  }
  chart.on('click', p => {
    if (p.dataType === 'edge') edge(edges[p.dataIndex]);
    if (p.dataType === 'node') node(byID.get(p.data.id), false);
  });
  chart.getZr().on('click', e => { if (!e.target) list(); });
  search.oninput = list;
  search.onkeydown = e => {
    if (e.key === 'Enter') panel.querySelector('.row')?.click();
  };
  document.addEventListener('keydown', e => {
    if (e.key === 'Escape') { search.value = ''; list(); }
  });
  $('reset').onclick = () => {search.value = ''; draw(); list();};
  list();
})();
