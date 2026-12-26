// Draws in the hidden web view of Drawings.swift. Each function returns
// { w, h, d, png } (points, base64) or { error }, the words for the reader.

// Read by the MathJax script when it loads after this one.
window.MathJax = { startup: { typeset: false }, svg: { fontCache: 'none' },
  options: { enableMenu: false, enableAssistiveMml: false },
  loader: { load: [] },
  tex: { packages: ['base','ams','newcommand','boldsymbol','braket','cancel','cases','color','mathtools','mhchem','noerrors','noundefined','physics','textmacros','unicode','upgreek','bbox','centernot','gensymb','textcomp'],
         maxMacros: 1000, maxBuffer: 20480 } };

// SVG to PNG, inside the web view.
window.acornPNG = async function(svg, w, h, scale) {
  const img = new Image();
  img.width = w * scale; img.height = h * scale;
  const src = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(svg);
  await new Promise((ok, no) => { img.onload = ok; img.onerror = () => no(new Error('picture')); img.src = src; });
  const c = document.createElement('canvas');
  c.width = Math.ceil(w * scale); c.height = Math.ceil(h * scale);
  c.getContext('2d').drawImage(img, 0, 0, c.width, c.height);
  return c.toDataURL('image/png').split(',')[1];
};

window.acornMath = async function(tex, block, size, color) {
  MathJax.texReset();
  const box = await MathJax.tex2svgPromise(tex, { display: block, em: 16, ex: 8, containerWidth: 100000 });
  const svg = box.querySelector('svg');
  const bad = svg.querySelector('[data-mml-node="merror"]');
  if (bad) return { error: bad.getAttribute('data-mjx-error') || 'This is not LaTeX.' };
  const v = svg.getAttribute('viewBox').split(' ').map(Number), k = size / 1000;
  const pad = 1, w = v[2] * k + 2 * pad, h = v[3] * k + 2 * pad;
  if (!(w > 2) || w > 6000 || h > 4000) return { error: 'The formula is too large.' };
  svg.setAttribute('viewBox', [v[0] - pad / k, v[1] - pad / k, v[2] + 2 * pad / k, v[3] + 2 * pad / k].join(' '));
  svg.setAttribute('width', w); svg.setAttribute('height', h);
  svg.style.color = color; svg.setAttribute('color', color);
  const scale = Math.min(3, 4000 / Math.max(w, h));
  return { w, h, d: (v[1] + v[3]) * k + pad, png: await acornPNG(new XMLSerializer().serializeToString(svg), w, h, scale) };
};

window.acornMermaid = async function(source, vars, zoom) {
  const stage = document.getElementById('stage');
  stage.innerHTML = '';
  mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', theme: 'base', htmlLabels: false, suppressErrorRendering: true,
    flowchart: { htmlLabels: false, useMaxWidth: false, padding: 12 }, class: { htmlLabels: false, useMaxWidth: false }, sequence: { useMaxWidth: false }, gantt: { useMaxWidth: false, useWidth: 760 },
    state: { useMaxWidth: false }, er: { useMaxWidth: false }, pie: { useMaxWidth: false }, journey: { useMaxWidth: false }, mindmap: { useMaxWidth: false }, timeline: { useMaxWidth: false },
    gitGraph: { useMaxWidth: false }, quadrantChart: { useMaxWidth: false }, xyChart: { useMaxWidth: false }, sankey: { useMaxWidth: false }, block: { useMaxWidth: false },
    secure: ['secure','securityLevel','startOnLoad','maxTextSize','suppressErrorRendering','maxEdges','htmlLabels','theme','themeVariables','themeCSS','fontFamily'],
    fontFamily: '-apple-system, system-ui, sans-serif', themeVariables: vars });
  let svg;
  try { svg = (await mermaid.render('d' + Date.now(), source, stage)).svg; }
  catch (e) { return { error: String(e && e.message || e).split('\n').slice(0, 4).join('\n') }; }
  stage.innerHTML = svg;
  const el = stage.querySelector('svg');
  const v = (el.getAttribute('viewBox') || '').split(/[ ,]+/).map(Number);
  const b = el.getBoundingClientRect();
  const w = (v[2] > 0 ? v[2] : b.width) * zoom, h = (v[3] > 0 ? v[3] : b.height) * zoom;
  el.setAttribute('width', w); el.setAttribute('height', h);
  // Without HTML labels Mermaid sets the words of a round mindmap node beside its middle.
  for (const n of el.querySelectorAll('g.mindmap-node')) {
    const label = n.querySelector('g.label'), shape = [...n.querySelectorAll('circle,rect,path,polygon')].find(x => !label || !label.contains(x));
    if (!label || !shape) continue;
    const a = shape.getBoundingClientRect(), t = label.getBoundingClientRect(), k = n.getScreenCTM().a || 1;
    const dx = (a.x + a.width / 2 - t.x - t.width / 2) / k, dy = (a.y + a.height / 2 - t.y - t.height / 2) / k;
    if (Math.abs(dx) > 1 || Math.abs(dy) > 1) label.setAttribute('transform', `translate(${dx},${dy}) ` + (label.getAttribute('transform') || ''));
  }
  el.style.maxWidth = 'none'; el.style.backgroundColor = 'transparent';
  const scale = Math.max(0.5, Math.min(2.5, 4600 / Math.max(w, h)));
  const text = new XMLSerializer().serializeToString(el);
  stage.innerHTML = '';
  return { w, h, d: 0, png: await acornPNG(text, w, h, scale) };
};
