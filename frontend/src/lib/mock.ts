// A simulated backend so the UI can be developed in a normal browser. It is
// only loaded by "vite dev" and is not part of the program.
import type { Item, Message, Probe, Progress, Seg, Settings, Update } from './types';

const MB = 1 << 20;
let cb: (m: Message) => void = () => {};
export const listen = (f: typeof cb) => { cb = f; };

const settings: Settings = {
  lang: (new URLSearchParams(location.search).get('lang') as 'ar') || 'ar', theme: (new URLSearchParams(location.search).get('theme') as 'dark') || 'system',
  dir: 'C:\\Users\\me\\Downloads', useCategories: true, maxActive: 3, conns: 0, limitOn: false, limit: 2 * MB, ask: false, catch: true, peek: true,
  catchMinKB: 1024, skipSites: [], clipboard: false, notify: true, autostart: false, openTorrents: false, remote: false, proxy: { mode: 'system', url: '' },
  schedule: { on: false, from: '02:00', to: '08:00', days: [0, 1, 2, 3, 4, 5, 6] }, ffmpeg: '', welcomed: false, uploadKB: 256, http3: false, updates: true,
};

const ago = (min: number) => new Date(Date.now() - min * 60000).toISOString();
let n = 0;
const make = (name: string, status: Item['status'], size: number, bytes: number, more: Partial<Item> = {}): Item => ({
  id: String(++n), status, name, url: `https://cdn.example.com/files/${encodeURIComponent(name)}`, host: 'cdn.example.com', page: '',
  dir: 'C:\\Users\\me\\Downloads\\' + (more.category ?? 'Other'), path: 'C:\\Users\\me\\Downloads\\' + name, category: 'Other', size, bytes,
  resumable: true, started: bytes > 0, video: false, torrent: false, height: 0, conns: 0, limit: 0, err: '', errHttp: 0, errText: '',
  added: ago(5), finished: '0001-01-01T00:00:00Z', retryAt: '0001-01-01T00:00:00Z', avgSpeed: 0, order: n, ...more,
});

const empty = new URLSearchParams(location.search).has('empty');
const items = new Map<string, Item>((empty ? [] : [
  make('ubuntu-26.10-desktop-amd64.iso', 'running', 5800 * MB, 2300 * MB, { category: 'Programs', host: 'releases.ubuntu.com' }),
  make('محاضرة الفيزياء - الفصل الثالث.mp4', 'running', 840 * MB, 120 * MB, { category: 'Video', host: 'lectures.edu.eg', video: true, height: 1080 }),
  make('Big Buck Bunny', 'running', 1700 * MB, 900 * MB, { category: 'Video', host: 'torrent', torrent: true, url: 'magnet:?xt=urn:btih:dd8255ecdc7ca55fb0bbf81323d87062db1f6d1c&dn=Big+Buck+Bunny' }),
  make('حلقة جديدة.mp4', 'running', -1, 0, { category: 'Video', host: 'youtube.com', video: true, url: 'https://www.youtube.com/watch?v=xxxxxxxxxxx' }),
  make('قديم.iso', 'waiting', 700 * MB, 90 * MB, { category: 'Programs', host: 'torrent', torrent: true, err: 'bt_nobody', retryAt: new Date(Date.now() + 90000).toISOString() }),
  make('مقطع خاص.mp4', 'failed', -1, 0, { category: 'Video', host: 'youtube.com', video: true, err: 'site', errText: 'site: This video is not available in your country' }),
  make('dataset-2026-full.tar.gz', 'failed', 3200 * MB, 1900 * MB, { category: 'Compressed', err: 'link_expired', errHttp: 403 }),
  make('design-assets.zip', 'queued', 460 * MB, 0, { category: 'Compressed' }),
  make('تقرير المبيعات النهائي.xlsx', 'paused', 48 * MB, 30 * MB, { category: 'Documents', host: 'drive.example.com' }),
  make('blender-5.1-windows-x64.msi', 'done', 390 * MB, 390 * MB, { category: 'Programs', finished: ago(30), avgSpeed: 21 * MB, host: 'download.blender.org' }),
  make('أغنية.flac', 'done', 38 * MB, 38 * MB, { category: 'Music', finished: ago(90), avgSpeed: 9 * MB }),
  make('كتاب تعلم البرمجة.pdf', 'done', 12 * MB, 12 * MB, { category: 'Documents', finished: ago(1500), avgSpeed: 6 * MB }),
  make('photos-backup.7z', 'done', 2100 * MB, 2100 * MB, { category: 'Compressed', finished: ago(9000), avgSpeed: 18 * MB }),
]).map((i) => [i.id, i]));

const segs = new Map<string, Seg[]>();
function split(i: Item, k: number): Seg[] {
  const out: Seg[] = [];
  let at = 0;
  for (let j = 0; j < k; j++) {
    const len = Math.floor(i.size / k * (0.6 + ((j * 37) % 80) / 100));
    const end = j === k - 1 ? i.size : Math.min(i.size, at + len);
    out.push({ s: at, p: at + Math.floor((end - at) * (0.2 + ((j * 53) % 60) / 100)), e: end, v: MB * (1 + (j % 4)), on: true });
    at = end;
  }
  return out;
}

setInterval(() => {
  const progress: Progress[] = [];
  const changed: Item[] = [];
  for (const i of items.values()) {
    if (i.status !== 'running') continue;
    if (i.size < 0) { progress.push({ id: i.id, bytes: 0, size: -1, speed: 0, conns: 0, preparing: true }); continue; }
    if (!segs.has(i.id)) segs.set(i.id, split(i, i.video ? 6 : 16));
    const list = segs.get(i.id)!;
    let v = 0;
    for (const g of list) {
      const d = Math.min(g.e - g.p, g.v * 0.2 * (0.7 + Math.random() * 0.6));
      g.p += Math.floor(d); v += d * 5; g.on = g.p < g.e;
    }
    i.bytes = list.reduce((a, g) => a + g.p - g.s, 0);
    progress.push({ id: i.id, bytes: i.bytes, size: i.size, speed: v, conns: list.filter((g) => g.on).length, segs: list.map((g) => ({ ...g })), ...(i.torrent ? { seeds: 4, up: 180 << 10 } : {}) });
    if (i.bytes >= i.size) { i.status = 'done'; i.finished = new Date().toISOString(); changed.push({ ...i }); }
  }
  if (progress.length) cb({ progress });
  if (changed.length) cb({ items: changed, finished: changed[0] });
}, 200);

const site = (sound = true): Probe => ({
  name: 'شرح الدرس الأول كامل.mp4', size: -1, resumable: true, category: 'Video', dir: settings.dir + '\\Video', soundDir: settings.dir + '\\Music', page: false, site: 'Youtube', seconds: 754,
  variants: [[2160, 60, 1900], [1440, 60, 1100], [1080, 60, 420], [720, 60, 210], [480, 25, 96], [360, 25, 58], [240, 25, 31], [144, 25, 18]].map(([height, fps, mb]) => ({ url: 'p', width: 0, height, fps, bandwidth: 0, size: mb * MB, pick: 'v' + height }))
    .concat(sound ? [{ url: 'p', width: 0, height: 0, fps: 0, bandwidth: 0, size: 12 * MB, pick: 'a', sound: true, ext: '.m4a' } as never] : []),
});
const holds = (): Probe => ({
  name: 'Open Movies 2026', size: 0, resumable: true, category: 'Video', dir: settings.dir + '\\Video', page: false, variants: null,
  torrent: { link: 'magnet:?xt=urn:btih:dd8255ecdc7ca55fb0bbf81323d87062db1f6d1c&dn=Open+Movies+2026', folder: true, files: [
    ...Array.from({ length: 16 }, (_, k) => ({ path: `الموسم ${1 + (k >> 3)}/حلقة ${String((k % 8) + 1).padStart(2, '0')}.mkv`, size: (320 + k * 9) * MB })),
    { path: '.pad/16384', size: 0 }, { path: 'Subs/English.srt', size: 90000 }, { path: 'Subs/Arabic.srt', size: 98000 }, { path: 'cover.jpg', size: 2 * MB }, { path: 'readme.txt', size: 1200 }] },
});

const newer = (): Update => ({ step: 'ready', version: '0.7.0', size: 35 * MB, done: 0, err: '', fresh: true, notes: { ar: 'سرعة أعلى مع التورنت.\nإصلاح مشكلة في التنزيل من مواقع الشركات.', en: 'Faster torrents.\nFixes downloads from company sites.' } });
if (location.search.includes('update=new')) setTimeout(() => cb({ update: newer() }), 1500);

const push = (...list: string[]) => cb({ items: list.filter((id) => items.has(id)).map((id) => ({ ...items.get(id)! })) });
const trash = new Map<string, Item>();
let signed = false, stopped = false;
const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

export async function call(method: string, ...a: any[]): Promise<any> {
  const set = (list: string[], status: Item['status']) => { list.forEach((id) => { const i = items.get(id); if (i && i.status !== 'done') { i.status = status; i.err = ''; } }); push(...list); };
  switch (method) {
    case 'Boot': return { items: [...items.values()].map((i) => ({ ...i })), settings, power: '', version: '0.6.0', ffmpeg: 'ffmpeg.exe', browser: '', tool: true, script: !location.search.includes('noscript'), sites: { 'youtube.com': '^/(watch|playlist)' }, home: !location.search.includes('noupdates'), updates: !location.search.includes('noupdates'), update: location.search.includes('update') ? newer() : { step: '' } };
    case 'Opened': return null;
    case 'Look': await wait(1500); if (a[0].includes('none')) throw new Error('no_video|x'); return site();
    case 'OpenTorrent': case 'ReadTorrent': case 'Inside': await wait(200); return holds();
    case 'Probe':
      await wait(a[0].startsWith('magnet:') ? 4000 : 900);
      if (a[0].startsWith('magnet:')) return holds();
      if (a[0].includes('private')) throw new Error('site|site: This video is not available in your country');
      if (a[0].includes('/playlist')) return { ...site(), variants: null, site: '', list: Array.from({ length: 42 }, (_, k) => ({ url: 'https://www.youtube.com/watch?v=' + k, title: `الدرس ${k + 1}: ${k % 3 ? 'تطبيق عملي على ما سبق' : 'مقدمة'}` })) };
      if (a[0].includes('youtube.com')) return site();
      if (a[0].includes('login') && !signed) throw new Error('login|HTTP 401');
      if (a[0].endsWith('/')) return { name: 'index.html', size: 4000, resumable: false, category: 'Other', dir: settings.dir, page: true, variants: null };
      if (a[0].includes('bad')) throw new Error('link_expired|HTTP 404');
      if (a[0].includes('m3u8')) return { name: 'video.mp4', size: -1, resumable: true, category: 'Video', dir: settings.dir + '\\Video', page: false, variants: [{ url: 'a', height: 1080, width: 1920, bandwidth: 5e6 }, { url: 'b', height: 720, width: 1280, bandwidth: 28e5 }, { url: 'c', height: 480, width: 854, bandwidth: 12e5 }] };
      return { name: decodeURIComponent(a[0].split('/').pop()), size: 734 * MB, resumable: true, category: 'Compressed', dir: settings.dir + '\\Compressed', page: false, variants: null };
    case 'Add': { const i = make(a[0].name || decodeURIComponent(a[0].url.split('/').pop()), a[0].later ? 'paused' : 'running', 734 * MB, 0); items.set(i.id, i); push(i.id); return { id: i.id, duplicate: '', relinked: false }; }
    case 'Expand': { const m = a[0].match(/\[(\d+)-(\d+)\]/); return m ? Array.from({ length: +m[2] - +m[1] + 1 }, (_, k) => a[0].replace(m[0], String(+m[1] + k).padStart(m[1].length, '0'))) : a[0].split(/\s+/).filter((x: string) => x.startsWith('http')); }
    case 'AddMany': a[0].links.forEach((u: string, k: number) => { const i = make(a[0].titles?.[k] ?? u.split('/').pop()!, 'queued', 90 * MB, 0); items.set(i.id, i); push(i.id); }); return a[0].links.length;
    case 'Pause': return set(a[0], 'paused');
    case 'Resume': return set(a[1], 'running');
    case 'PauseAll': return set([...items.values()].filter((i) => ['running', 'queued'].includes(i.status)).map((i) => i.id), 'paused');
    case 'ResumeAll': return set([...items.values()].filter((i) => i.status === 'paused').map((i) => i.id), 'running');
    case 'Remove': a[1].forEach((id: string) => { trash.set(id, items.get(id)!); items.delete(id); }); return cb({ removed: a[1] });
    case 'Undo': a[0].forEach((id: string) => items.set(id, trash.get(id)!)); return push(...a[0]);
    case 'Relink': await wait(700); return set([a[0]], 'running');
    case 'Hash': await wait(700); return 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855';
    case 'Login': await wait(300); signed = a[2] === 'pw'; return;
    case 'Logins': return [{ site: 'https://files.example.com', user: 'mona' }, { site: 'ftp://10.0.0.5', user: 'مستخدم' }];
    case 'Phone': case 'RenewPhone': return { on: settings.remote, error: false, links: settings.remote ? ['http://192.168.1.14:8787/#k=Zk3x9QpLw2Vt7RbNc5Yh8Jd4', 'http://10.8.0.2:8787/#k=Zk3x9QpLw2Vt7RbNc5Yh8Jd4'] : [] };
    case 'StopGrab': stopped = true; return;
    case 'Grab': {
      stopped = false;
      for (let k = 1; k <= 30 && !stopped; k++) { await wait(100); cb({ grab: { pages: k, files: k * 7, left: 30 - k } }); }
      return a[0].url.includes('none') ? [] : Array.from({ length: 24 }, (_, k) => 'https://site.example.com/files/lesson-' + (k + 1) + '.pdf');
    }
    case 'SetSettings': Object.assign(settings, a[0]); return;
    case 'Paste': return navigator.clipboard?.readText?.() ?? '';
    case 'PickFolder': return 'D:\\Files';
    case 'MagnetOpener': return location.search.includes('taken') ? { mine: false, name: 'qBittorrent' } : { mine: settings.openTorrents, name: '' };
    case 'ExtensionFolder': return 'C:\\Barq\\extension';
    case 'CheckUpdate': await wait(1200); if (location.search.includes('offline')) throw new Error('upd_net|x'); return location.search.includes('update') ? newer() : { step: '' };
    case 'InstallUpdate': {
      for (let k = 0; k <= 35; k++) { cb({ update: { ...newer(), fresh: false, step: 'loading', done: k * MB } }); await wait(90); }
      cb({ update: { ...newer(), fresh: false, step: 'installing', done: 35 * MB } }); await wait(1500);
      return cb({ update: { ...newer(), fresh: false, err: 'upd_folder' } });
    }
  }
}
