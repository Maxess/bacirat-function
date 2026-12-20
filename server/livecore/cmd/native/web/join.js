// Pupil panel: the live «ورود به کلاس» button and the transition into
// the class. One server-sent stream replaces page refreshes — the class
// itself pushes the button alive — and the click carries the pupil
// across with a veil that blooms from the button and is lifted again on
// the classroom's first paint (server-set cookie, no inline script).
(() => {
 const card = document.querySelector('.join-card');
 const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches;
 const OFF = 'فعلاً کلاسی در حال برگزاری نیست؛ به‌محض شروع زنگ کلاس شما دکمه فعال می‌شود.';
 const ACTIVE = title => {
 const t = document.createElement('bdi');
 t.textContent = title || 'کلاس شما';
 const hint = document.createElement('small');
 hint.className = 'join-hint';
 hint.append('الان ', t, ' برقرار است؛ با یک کلیک مستقیم وارد همان کلاس می‌شوید.');
 return hint;
 };
 if (card) {
 let cur = card.querySelector('a.join-now')?.getAttribute('href') || '';
 const es = new EventSource('/portal/join-events');
 es.onmessage = ev => {
 let d;
 try { d = JSON.parse(ev.data); } catch { return; }
 const href = d.slot ? '/lesson?slot=' + encodeURIComponent(d.slot) : '';
 if (href === cur) return;
 cur = href;
 const btn = card.querySelector('.join-now');
 const hint = card.querySelector('.join-hint');
 if (href) {
 const a = document.createElement('a');
 a.className = 'join-now join-live';
 a.href = href;
 a.textContent = 'ورود به کلاس';
 btn?.replaceWith(a);
 hint?.replaceWith(ACTIVE(d.title));
 const r = a.getBoundingClientRect();
 if (r.bottom < 0 || r.top > innerHeight) a.scrollIntoView({ block: 'center', behavior: reduced ? 'auto' : 'smooth' });
 } else {
 const s = document.createElement('span');
 s.className = 'join-now join-off';
 s.setAttribute('aria-disabled', 'true');
 s.textContent = 'ورود به کلاس';
 btn?.replaceWith(s);
 if (hint) hint.textContent = OFF;
 }
 };
 // A dropped stream reconnects by itself; a refused one (expired
 // session) leaves the last known state alone.
 es.onerror = () => { if (es.readyState === EventSource.CLOSED) es.close(); };
 }
 // The transition: the button dives, a brand-coloured veil blooms from
 // its centre over the page, and the classroom lifts the same veil on
 // arrival — one continuous move, transform-only and GPU-friendly.
 document.addEventListener('click', ev => {
 const a = ev.target.closest?.('.join-card a.join-now');
 if (!a || reduced || ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
 ev.preventDefault();
 const href = a.href;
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
 setTimeout(() => {
 document.cookie = 'baci_join_veil=1;path=/;max-age=5;SameSite=Lax;Secure';
 location.assign(href);
 }, 560);
 }, { passive: false });
 // Returning via back/forward must not leave the veil over the page.
 addEventListener('pageshow', () => document.querySelectorAll('.join-veil').forEach(v => v.remove()));
})();
