// The small button on a video. It is added to a page only after the page has
// really loaded a video that can be downloaded.
(() => {
  if (globalThis.barqButton) return globalThis.barqButton.again();
  // Many sites change the page without loading a new one, so whether there is
  // something to offer is asked again for every address.
  let at = location.href;
  let have = true;
  globalThis.barqButton = { again() { at = location.href; have = true; } };

  const box = document.createElement('div');
  box.style.cssText = 'all:initial;position:fixed;z-index:2147483647;top:0;left:0;display:none';
  const root = box.attachShadow({ mode: 'closed' });
  root.innerHTML = `<style>
    * { box-sizing: border-box; }
    .bar { display: flex; width: fit-content; margin-left: auto; height: 34px; border-radius: 9px; overflow: hidden; background: #1b2230; color: #e9edf5; font: 600 13px/34px "Segoe UI", system-ui, sans-serif; box-shadow: 0 4px 18px rgb(6 9 16 / .45), 0 0 0 1px rgb(176 198 236 / .22); }
    button { all: unset; cursor: pointer; display: flex; align-items: center; gap: 7px; }
    button:hover { background: #2a3447; }
    button:focus-visible { outline: 2px solid #ffc940; outline-offset: -2px; }
    .go { padding: 0 11px; }
    .x { width: 28px; justify-content: center; color: #8a96ac; }
    svg { flex: none; }
    .busy svg { animation: wait .7s ease-in-out infinite alternate; }
    .busy .go { cursor: default; }
    @keyframes wait { to { opacity: .25; } }
    @media (prefers-reduced-motion: reduce) { .busy svg { animation: none; opacity: .5; } }
    .list { margin-top: 5px; min-width: 240px; max-width: 340px; overflow-y: auto; overscroll-behavior: contain; scrollbar-width: thin; scrollbar-color: #56637c transparent; padding: 5px; border-radius: 10px; background: #2a3447; color: #e9edf5; font: 13px/1.4 "Segoe UI", system-ui, sans-serif; box-shadow: 0 12px 36px rgb(6 9 16 / .5), 0 0 0 1px rgb(176 198 236 / .2); }
    .list button { box-sizing: border-box; width: 100%; justify-content: space-between; padding: 7px 9px; border-radius: 6px; gap: 14px; }
    .list button:hover { background: rgb(176 198 236 / .13); }
    .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .note { direction: ltr; unicode-bidi: isolate; color: #b1bbcd; white-space: nowrap; }
    .tall { direction: ltr; unicode-bidi: isolate; font-weight: 600; font-variant-numeric: tabular-nums; }
    .tall i { margin-inline-start: 6px; color: #b1bbcd; font: 400 12px "Segoe UI", system-ui, sans-serif; }
    .list p { margin: 0; padding: 7px 9px; color: #b1bbcd; }
    .list .more { margin-top: 5px; border-radius: 0 0 6px 6px; border-top: 1px solid rgb(176 198 236 / .16); color: #ffc940; }
    [hidden] { display: none; }
  </style>
  <div class="bar"><button class="go"><svg width="16" height="16" viewBox="0 0 100 100"><path fill="#ffc940" d="M66 0L22 45L46 45L35 75L80 30L56 30Z"/><path fill="none" stroke="#e9edf5" stroke-width="14.5" d="M9 50V68Q9 91 32 91H68Q91 91 91 68V43"/></svg><span></span></button><button class="x"><svg width="10" height="10" viewBox="0 0 10 10" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"><path d="M1 1l8 8M9 1L1 9"/></svg></button></div>
  <div class="list" hidden></div>`;
  const $ = (s) => root.querySelector(s);
  const label = $('.go span');
  const list = $('.list');
  const bar = $('.bar');

  let t = {};
  let video = null;
  let hide = 0;
  let busy = false;
  let last = null; // the qualities that were found last

  // After an update of the extension this old copy can no longer reach it.
  const ask = (m) => (chrome.runtime?.id ? chrome.runtime.sendMessage(m).catch(() => null) : Promise.resolve(null));
  const text = (n) => (n > 0 ? (n >= 1 << 30 ? (n / (1 << 30)).toFixed(2) + ' GB' : (n / (1 << 20)).toFixed(n < 10 << 20 ? 1 : 0) + ' MB') : '');
  const speed = (n) => (n / 1e6).toFixed(1) + ' Mb/s';

  function under(x, y) {
    let best = null;
    for (const v of document.querySelectorAll('video')) {
      const r = v.getBoundingClientRect();
      if (r.width < 200 || r.height < 110 || x < r.left || x > r.right || y < r.top || y > r.bottom) continue;
      if (!best || r.width * r.height > best.area) best = { v, area: r.width * r.height };
    }
    return best?.v ?? null;
  }
  function place() {
    if (!video?.isConnected) return vanish();
    const r = video.getBoundingClientRect();
    box.style.display = 'block';
    const wide = box.offsetWidth || 150;
    const top = Math.max(6, Math.min(r.top + 12, innerHeight - (list.hidden ? 40 : 240))); // the list needs some room below
    box.style.transform = `translate(${Math.max(6, Math.min(innerWidth - wide - 6, r.right - wide - 12))}px, ${top}px)`;
    list.style.maxHeight = Math.min(380, innerHeight - top - 48) + 'px';
  }
  function vanish() {
    box.style.display = 'none';
    close();
  }
  const seen = () => { const r = video?.getBoundingClientRect(); return !!r && r.bottom > 0 && r.top < innerHeight; };
  // It stays while an answer is on its way, and as long as there is a list to choose from.
  const away = () => (busy || (!list.hidden && seen()) ? place() : vanish());
  const scrolled = (e) => { if (video && e.target.contains?.(video)) away(); }; // not when a chat beside it moves
  function close() {
    list.hidden = true;
    if (!busy) label.textContent = t.video;
  }
  function stay() {
    clearTimeout(hide);
    hide = setTimeout(() => { if (list.hidden && !busy) away(); }, 2200);
  }
  function move(e) {
    if (!chrome.runtime?.id) return stop();
    if (location.href !== at) void check();
    if (!have) return away();
    if (e.composedPath().includes(box)) return stay();
    const v = under(e.clientX, e.clientY);
    if (!v) return;
    video = v;
    place();
    stay();
  }
  async function check() {
    at = location.href;
    have = false;
    close(); // what it offers belongs to the page before
    const mine = at, r = await ask({ type: 'list' });
    if (mine === at && r?.items?.length) have = true;
  }
  function stop() {
    removeEventListener('mousemove', move, true);
    removeEventListener('scroll', scrolled, true);
    removeEventListener('pointerdown', outside, true);
    box.remove();
  }
  const outside = (e) => { if (!list.hidden && !e.composedPath().includes(box)) { close(); stay(); } };

  /** Shows that something is going on. The button stays until it is over. */
  function work(words) {
    busy = true;
    list.hidden = true;
    bar.classList.add('busy');
    label.textContent = words;
    place();
  }
  function say(words) {
    bar.classList.remove('busy');
    label.textContent = words;
    place();
    setTimeout(() => { busy = false; close(); stay(); }, 2600);
  }
  const wrong = (r) => (!r || r.error === 'offline' ? t.offline : t.codes[r.error] ?? t.failed);

  function row(start, end, act) {
    const b = document.createElement('button');
    const note = document.createElement('span');
    note.className = 'note';
    note.textContent = end;
    b.append(start, note);
    b.onclick = (e) => { if (e.isTrusted) act(); }; // pages cannot press it
    return b;
  }
  function line(words) {
    const p = document.createElement('p');
    p.textContent = words;
    return p;
  }
  /** Where everything else about a video is decided: the window of the program. */
  function elsewhere(words, url) {
    const b = row(words, '', () => void open(url));
    b.className = 'more';
    return b;
  }
  function show(words, rows) {
    busy = false;
    bar.classList.remove('busy');
    label.textContent = words;
    list.replaceChildren(...rows);
    list.hidden = false;
    place();
    list.scrollTop = 0;
  }

  /** Says what went wrong, and what can be done about it. */
  function sorry(r, url, again) {
    const passing = ['site_check', 'site', 'network', 'http'].includes(r.error); // it may work the next time
    show(t.video, [line(wrong(r)), ...(passing ? [row(t.again, '', () => void again())] : []), elsewhere(t.why, url)]);
  }

  async function open(url) {
    work(t.sending);
    const r = await ask({ type: 'pick', url });
    say(r?.ok ? t.sent : wrong(r));
  }
  /** Asks which qualities a video has, and starts it if there is only one. */
  async function look(url) {
    const page = at;
    const known = last?.url === url && Date.now() - last.time < 5 * 60000;
    if (!known) work(t.reading);
    const r = known ? last.r : await ask({ type: 'look', url });
    if (page !== location.href) return void (busy = false, bar.classList.remove('busy'), close(), stay());
    if (r?.opened) return say(t.sent);
    if (!r || r.error === 'offline') return say(t.offline);
    if (!r.ok) return sorry(r, url, () => look(url));
    if (r.choices.length < 2) return void take(url, r.token, 0);
    last = { url, r, time: Date.now() };
    show(t.choose, [
      ...r.choices.map((c, i) => {
        const name = document.createElement('span');
        name.className = 'tall';
        name.textContent = c.sound ? t.sound : c.height ? c.height + 'p' : c.rate ? speed(c.rate) : t.original;
        if (c.fps > 30) name.append(Object.assign(document.createElement('i'), { textContent: c.fps }));
        return row(name, c.size ? text(c.size) : c.height && c.rate ? speed(c.rate) : '', () => void take(url, r.token, i));
      }),
      ...(r.less ? [line(t.less)] : []),
      elsewhere(t.more, url),
    ]);
  }
  async function take(url, token, choice) {
    work(t.starting);
    const r = await ask({ type: 'take', url, token, choice });
    if (r?.ok) return say(t.started);
    if (r?.error === 'gone') return void (last = null, look(url)); // the program was closed meanwhile, or the list is old
    if (!r || r.error === 'offline' || r.error === 'already') return say(wrong(r));
    sorry(r, url, () => take(url, token, choice));
  }

  $('.go').onclick = async (e) => {
    if (busy || !e.isTrusted) return;
    if (!list.hidden) return close();
    busy = true;
    const r = await ask({ type: 'list' });
    if (!r?.items?.length) return say(r ? t.failed : t.offline);
    if (r.items.length === 1) return void look(r.items[0].url);
    show(t.video, r.items.map((m) => {
      const name = document.createElement('bdi');
      name.className = 'name';
      name.textContent = m.site || m.hls ? document.title || m.name : m.name;
      const b = row(name, m.site ? t.stream : m.hls ? (m.height ? m.height + 'p' : t.stream) : m.audio ? t.audio + ' ' + text(m.size) : text(m.size), () => void look(m.url));
      if (m.site) b.lastChild.style.direction = 'inherit';
      return b;
    }));
  };
  $('.x').onclick = stop;
  root.addEventListener('keydown', (e) => { if (e.key === 'Escape') close(); });
  // Clicks and keys on the button must not pause the video behind it.
  for (const e of ['click', 'pointerdown', 'mousedown', 'dblclick', 'keydown', 'keyup']) box.addEventListener(e, (x) => x.stopPropagation());

  void ask({ type: 'list' }).then((r) => {
    if (!r?.t) return;
    t = r.t;
    label.textContent = t.video;
    $('.x').title = t.close;
    root.querySelector('.bar').dir = list.dir = r.rtl ? 'rtl' : 'ltr';
    document.documentElement.append(box);
    addEventListener('mousemove', move, true);
    addEventListener('scroll', scrolled, { capture: true, passive: true });
    addEventListener('pointerdown', outside, true);
  });
})();
