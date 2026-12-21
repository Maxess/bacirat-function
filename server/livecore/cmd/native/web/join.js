// Pupil panel: the live «ورود به کلاس» button, the transition into the
// class, and the portal footer credit. One server-sent stream replaces
// page refreshes — the class itself pushes the button alive — and the
// tap morphs the button into the platform mark, lifts the credit from
// the footer up to the centre (connected Persian, letters rising one by
// one), blooms a cheap transform-only veil, and crosses over only once
// the classroom has had time to load behind it.
(() => {
 const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches;
 const OFF = 'فعلاً کلاسی در حال برگزاری نیست؛ به‌محض شروع زنگ کلاس شما دکمه فعال می‌شود.';
 const markSVG = () => {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('class', 'join-mark');
  svg.setAttribute('viewBox', '0 0 48 48');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('focusable', 'false');
  const rect = (x, y, w, h, r, fill, op) => {
   const n = document.createElementNS(ns, 'rect');
   n.setAttribute('x', x); n.setAttribute('y', y);
   n.setAttribute('width', w); n.setAttribute('height', h);
   n.setAttribute('rx', r); n.setAttribute('fill', fill);
   if (op) n.setAttribute('opacity', op);
   svg.append(n);
  };
  rect('4', '4', '40', '40', '11', '#0d4a45');
  rect('11', '14', '26', '4.5', '2.25', '#94f5de');
  rect('11', '22', '18', '4.5', '2.25', '#94f5de', '.72');
  const dot = document.createElementNS(ns, 'circle');
  dot.setAttribute('cx', '33'); dot.setAttribute('cy', '31');
  dot.setAttribute('r', '5'); dot.setAttribute('fill', '#b5ec63');
  svg.append(dot);
  return svg;
 };
 const liveAnchor = href => {
  const a = document.createElement('a');
  a.className = 'join-now join-live';
  a.href = href;
  const label = document.createElement('span');
  label.className = 'join-label';
  label.textContent = 'ورود به کلاس';
  a.append(markSVG(), label);
  return a;
 };
 const liveHint = title => {
  const t = document.createElement('bdi');
  t.textContent = title || 'کلاس شما';
  const s = document.createElement('small');
  s.className = 'join-hint';
  s.append('الان ', t, ' برقرار است؛ با یک کلیک مستقیم وارد همان کلاس می‌شوید.');
  return s;
 };
 // Warm the classroom document so the longer transition lands on a page
 // the browser has already fetched.
 const prefetch = href => {
  if (!href) return;
  const l = document.createElement('link');
  l.rel = 'prefetch';
  l.as = 'document';
  l.href = href;
  document.head.append(l);
 };
 // 1) Live button: one stream per open dashboard; a push from the class
 // lights the button up or dims it again without a refresh.
 const card = document.querySelector('.join-card');
 if (card) {
  let cur = card.querySelector('a.join-now')?.getAttribute('href') || '';
  if (cur) prefetch(cur);
  const es = new EventSource('/portal/join-events');
  es.onmessage = ev => {
   let d;
   try { d = JSON.parse(ev.data); } catch { return; }
   const href = d.slot ? '/lesson?slot=' + encodeURIComponent(d.slot) : '';
   if (href === cur) return;
   cur = href;
   const btn = card.querySelector('.join-now');
   const oldHint = card.querySelector('.join-hint');
   if (href) {
    const a = liveAnchor(href);
    btn?.replaceWith(a);
    oldHint?.replaceWith(liveHint(d.title));
    prefetch(href);
    const r = a.getBoundingClientRect();
    if (r.bottom < 0 || r.top > innerHeight) a.scrollIntoView({ block: 'center', behavior: reduced ? 'auto' : 'smooth' });
   } else {
    const s = document.createElement('span');
    s.className = 'join-now join-off';
    s.setAttribute('aria-disabled', 'true');
    s.textContent = 'ورود به کلاس';
    btn?.replaceWith(s);
    if (oldHint) oldHint.textContent = OFF;
   }
  };
  // A dropped stream reconnects by itself; a refused one (expired
  // session) leaves the last known state alone.
  es.onerror = () => { if (es.readyState === EventSource.CLOSED) es.close(); };
 }
 // 2) The credit flight: the connected footer line travels from its
 // place up to the centre of the screen, growing three-fold. Every
 // clone keeps the whole string as ONE text node — Persian stays
 // joined — and is clipped to a single letter, so the letters arrive
 // one by one while the word never breaks apart.
 const creditFlight = () => {
  const line = document.querySelector('.site-credit .credit-line');
  if (!line || !line.firstChild || !line.textContent.trim()) return null;
  const text = line.textContent;
  const r0 = line.getBoundingClientRect();
  if (!r0.width || !r0.height) return null;
  const tn = line.firstChild;
  const range = document.createRange();
  const tx = innerWidth / 2 - r0.left - 1.5 * r0.width;
  const ty = innerHeight / 2 - r0.top - 1.5 * r0.height;
  let n = 0;
  for (let i = 0; i < text.length; i++) {
   if (text[i] === ' ') continue;
   range.setStart(tn, i);
   range.setEnd(tn, i + 1);
   const lr = range.getBoundingClientRect();
   if (!lr.width && !lr.height) continue;
   const clone = line.cloneNode(true);
   clone.className = 'credit-line fly-letter';
   clone.style.left = r0.left + 'px';
   clone.style.top = r0.top + 'px';
   clone.style.clipPath = 'inset(' + (lr.top - r0.top) + 'px ' + (r0.right - lr.right) + 'px ' + (r0.bottom - lr.bottom) + 'px ' + (lr.left - r0.left) + 'px)';
   clone.style.setProperty('--tx', tx + 'px');
   clone.style.setProperty('--ty', ty + 'px');
   clone.style.animationDelay = (i * 0.06).toFixed(2) + 's';
   document.body.append(clone);
   n++;
  }
  if (n) {
   line.style.visibility = 'hidden';
   return 1750;
  }
  return null;
 };
 // 3) The transition: morph, credit flight, veil bloom, crossing.
 document.addEventListener('click', ev => {
  const a = ev.target.closest?.('.join-card a.join-now');
  if (!a || reduced || ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
  ev.preventDefault();
  const href = a.href;
  document.cookie = 'baci_join_veil=1;path=/;max-age=5;SameSite=Lax';
  prefetch(href);
  const fly = creditFlight();
  a.classList.add('join-morph');
  setTimeout(() => {
   const r = a.getBoundingClientRect();
   const cx = r.left + r.width / 2;
   const cy = r.top + r.height / 2;
   const far = Math.hypot(Math.max(cx, innerWidth - cx), Math.max(cy, innerHeight - cy));
   const veil = document.createElement('div');
   veil.className = 'join-veil';
   veil.style.setProperty('--x', cx + 'px');
   veil.style.setProperty('--y', cy + 'px');
   veil.style.setProperty('--d', Math.ceil(far * 2) + 'px');
   document.body.append(veil);
   a.classList.add('join-dive');
   requestAnimationFrame(() => requestAnimationFrame(() => veil.classList.add('open')));
   // The classroom keeps loading behind the veil; a beat after the
   // bloom the pupil crosses over.
   setTimeout(() => location.assign(href), fly ? 700 : 500);
  }, fly ? 1550 : 320);
 }, { passive: false });
 // 4) Returning via back/forward must not leave the veil or the flight
 // of letters over the page.
 addEventListener('pageshow', () => {
  document.querySelectorAll('.join-veil,.fly-letter').forEach(el => el.remove());
  const line = document.querySelector('.site-credit .credit-line');
  if (line) line.style.visibility = '';
 });
})();
