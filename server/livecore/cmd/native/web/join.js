// Join transition: the tap turns the button into the platform mark,
// then a cheap transform-only veil blooms and the classroom lifts it.
// Everything runs on transform/opacity so weak devices stay smooth.
addEventListener('DOMContentLoaded', () => {
    const btn = document.querySelector('a.join-now');
    if (btn) {
        const instant = matchMedia('(prefers-reduced-motion: reduce)').matches;
        btn.addEventListener('click', event => {
            event.preventDefault();
            document.cookie = 'baci_join_veil=1; Path=/; Max-Age=5; SameSite=Lax';
            btn.classList.add('join-morph');
            const launch = () => {
                document.querySelector('.join-veil')?.classList.add('open');
                btn.classList.add('join-dive');
                setTimeout(() => location.assign(btn.href), instant ? 0 : 500);
            };
            instant ? launch() : setTimeout(launch, 320);
        });
    }
    // Footer credit: each letter of «سید مهدی بیات» gets its own beat,
    // revealed once the footer scrolls into view.
    const credit = document.querySelector('.site-credit');
    if (credit) {
        const host = credit.querySelector('[data-credit]');
        const text = host ? host.dataset.credit || '' : '';
        [...text].forEach((ch, i) => {
            const letter = document.createElement('i');
            if (ch === ' ') {
                letter.className = 'sp';
            } else {
                letter.textContent = ch;
            }
            letter.style.setProperty('--d', (i * 0.07).toFixed(2) + 's');
            if (host) host.append(letter);
        });
        if (matchMedia('(prefers-reduced-motion: reduce)').matches || !('IntersectionObserver' in window)) {
            credit.classList.add('on');
        } else {
            const io = new IntersectionObserver(entries => {
                for (const entry of entries) {
                    if (entry.isIntersecting) {
                        credit.classList.add('on');
                        io.disconnect();
                    }
                }
            }, { threshold: 0.6 });
            io.observe(credit);
        }
    }
});
