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
    .list { margin-top: 5px; min-width: 240px; max-width: 340px; padding: 5px; border-radius: 10px; background: #2a3447; color: #e9edf5; font: 13px/1.4 "Segoe UI", system-ui, sans-serif; box-shadow: 0 12px 36px rgb(6 9 16 / .5), 0 0 0 1px rgb(176 198 236 / .2); }
    .list button { box-sizing: border-box; width: 100%; justify-content: space-between; padding: 7px 9px; border-radius: 6px; gap: 14px; }
    .list button:hover { background: rgb(176 198 236 / .13); }
    .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .note { direction: ltr; unicode-bidi: isolate; color: #b1bbcd; white-space: nowrap; }
    [hidden] { display: none; }
  </style>
  <div class="bar"><button class="go"><svg width="16" height="16" viewBox="0 0 100 100"><path fill="#ffc940" d="M66 0L22 45L46 45L35 75L80 30L56 30Z"/><path fill="none" stroke="#e9edf5" stroke-width="14.5" d="M9 50V68Q9 91 32 91H68Q91 91 91 68V43"/></svg><span></span></button><button class="x"><svg width="10" height="10" viewBox="0 0 10 10" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"><path d="M1 1l8 8M9 1L1 9"/></svg></button></div>
  <div class="list" hidden></div>`;
  const $ = (s) => root.querySelector(s);
  const label = $('.go span');
  const list = $('.list');

  let t = {};
  let video = null;
  let hide = 0;
  let busy = false;

  // After an update of the extension this old copy can no longer reach it.
  const ask = (m) => (chrome.runtime?.id ? chrome.runtime.sendMessage(m).catch(() => null) : Promise.resolve(null));
  const text = (n) => (n > 0 ? (n >= 1 << 30 ? (n / (1 << 30)).toFixed(2) + ' GB' : (n / (1 << 20)).toFixed(n < 10 << 20 ? 1 : 0) + ' MB') : '');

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
    if (!video?.isConnected) return away();
    const r = video.getBoundingClientRect();
    box.style.display = 'block';
    const wide = box.offsetWidth || 150;
    box.style.transform = `translate(${Math.max(6, Math.min(innerWidth - wide - 6, r.right - wide - 12))}px, ${Math.max(6, r.top + 12)}px)`;
  }
  function away() {
    box.style.display = 'none';
    list.hidden = true;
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
    const mine = at, r = await ask({ type: 'list' });
    if (mine === at && r?.items?.length) have = true;
  }
  function stop() {
    removeEventListener('mousemove', move, true);
    removeEventListener('scroll', away, true);
    box.remove();
  }
  async function say(answer) {
    label.textContent = answer?.ok ? t.sent : answer?.error === 'offline' || !answer ? t.offline : t.failed;
    place();
    setTimeout(() => { label.textContent = t.video; busy = false; stay(); }, 2600);
  }
  async function send(url) {
    list.hidden = true;
    busy = true;
    label.textContent = t.sending;
    place();
    await say(await ask({ type: 'pick', url }));
  }

  $('.go').onclick = async () => {
    if (busy) return;
    if (!list.hidden) return void (list.hidden = true);
    const r = await ask({ type: 'list' });
    if (!r?.items?.length) return void say(r && { ok: false });
    if (r.items.length === 1) return void send(r.items[0].url);
    list.replaceChildren(...r.items.map((m) => {
      const b = document.createElement('button');
      const name = document.createElement('bdi');
      name.className = 'name';
      name.textContent = m.site || m.hls ? document.title || m.name : m.name;
      const note = document.createElement('span');
      note.className = 'note';
      if (m.site) note.style.direction = 'inherit';
      note.textContent = m.site ? t.stream : m.hls ? (m.height ? m.height + 'p' : t.stream) : m.audio ? t.audio + ' ' + text(m.size) : text(m.size);
      b.append(name, note);
      b.onclick = () => void send(m.url);
      return b;
    }));
    list.hidden = false;
    place();
  };
  $('.x').onclick = stop;
  // Clicks on the button must not pause the video behind it.
  for (const e of ['click', 'pointerdown', 'mousedown', 'dblclick']) box.addEventListener(e, (x) => x.stopPropagation());

  void ask({ type: 'list' }).then((r) => {
    if (!r?.t) return;
    t = r.t;
    label.textContent = t.video;
    $('.x').title = t.close;
    root.querySelector('.bar').dir = list.dir = r.rtl ? 'rtl' : 'ltr';
    document.documentElement.append(box);
    addEventListener('mousemove', move, true);
    addEventListener('scroll', away, { capture: true, passive: true });
  });
})();
