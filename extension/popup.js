const $ = (id) => document.getElementById(id);
const ask = (m) => chrome.runtime.sendMessage(m).catch(() => ({ ok: false, error: 'offline' }));
const megabytes = (n) => (n > 0 ? (n >= 1 << 30 ? (n / (1 << 30)).toFixed(2) + ' GB' : (n / (1 << 20)).toFixed(n < 10 << 20 ? 1 : 0) + ' MB') : '');

const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
const s = await ask({ type: 'state', tabId: tab.id });
const t = s?.t;

async function run(m) {
  const r = await ask(m);
  if (r?.ok) return window.close();
  $('error').textContent = r?.error === 'offline' ? t.offline : t.failed;
  $('error').hidden = false;
}

if (t) {
  document.documentElement.dir = s.rtl ? 'rtl' : 'ltr';
  $('state').textContent = s.running ? t.running : t.notRunning;
  $('open').textContent = t.open;
  $('open').onclick = () => run({ type: 'show' });

  document.querySelector('#videos h2').textContent = t.videos;
  $('none').textContent = t.noVideos;
  $('none').hidden = s.items.length > 0;
  $('list').replaceChildren(...s.items.map((m) => {
    const b = document.createElement('button');
    const name = document.createElement('bdi');
    name.textContent = m.site || m.hls ? tab.title : m.name;
    const note = document.createElement('span');
    if (m.site) note.dir = 'auto';
    note.textContent = m.site ? t.stream : m.hls ? (m.height ? m.height + 'p' : '') : megabytes(m.size);
    b.append(name, note);
    b.onclick = () => run({ type: 'pickIn', tabId: tab.id, url: m.url });
    return b;
  }));

  document.querySelector('#links span').textContent = t.links;
  document.querySelector('#links b').textContent = s.links;
  $('links').disabled = !s.links;
  $('links').onclick = () => run({ type: 'links', tabId: tab.id });

  $('catch').textContent = t.catch;
  $('all').checked = !s.off;
  $('here').textContent = `${t.here} ${s.site}`;
  $('site').checked = !s.skipped;
  $('site').disabled = s.off;
  $('siteRow').hidden = !/^https?:/.test(tab.url ?? '');
  $('all').onchange = (e) => { $('site').disabled = !e.target.checked; void ask({ type: 'off', value: !e.target.checked }); };
  $('site').onchange = (e) => void ask({ type: 'site', site: s.site, value: e.target.checked });
}
document.body.className = 'ready';
