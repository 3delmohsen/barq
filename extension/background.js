import { words } from './strings.js';
import { STORE } from './edition.js';

const HOST = 'app.barq.host';
const BROWSER = navigator.userAgent.includes('Firefox/') ? 'Firefox' : navigator.userAgent.includes('Edg/') ? 'Edge' : 'Chrome';
const WEB = ['http://*/*', 'https://*/*'];
const FILES = /\.(mp4|mkv|avi|mov|wmv|flv|webm|m4v|mpe?g|3gp|m3u8|mpd|mp3|wav|flac|m4a|aac|ogg|opus|wma|pdf|docx?|xlsx?|pptx?|csv|epub|odt|exe|msi|msix|apk|dmg|iso|img|zip|rar|7z|tar|gz|bz2|xz|zst|tgz|cab|torrent)$/i;

// ---- the program -----------------------------------------------------------

let port = null;
let count = 0;
let resting = 0;
const asked = new Map(); // question number -> { port, done }

function connect() {
  if (port) return port;
  const p = chrome.runtime.connectNative(HOST);
  p.onMessage.addListener((m) => asked.get(m.n)?.done(m));
  p.onDisconnect.addListener(() => {
    void chrome.runtime.lastError; // not installed, or closed
    if (port === p) port = null;
    for (const q of [...asked.values()]) if (q.port === p) q.done({ ok: false, error: 'offline' });
  });
  return (port = p);
}

/** Asks the program something. Never throws: no answer is { ok: false }. */
function call(message, ms = 45000) {
  if (STORE) {
    const barred = (url) => under(host(url), ['youtube.com', 'youtu.be', 'youtube-nocookie.com', 'googlevideo.com']);
    if (message.links) message = { ...message, links: message.links.filter((x) => !barred(x)) };
    if (barred(message.url ?? '') || message.links?.length === 0) return Promise.resolve({ ok: false, error: 'failed' });
  }
  return new Promise((resolve) => {
    const n = ++count;
    const done = (answer) => {
      clearTimeout(timer);
      asked.delete(n);
      resolve(answer);
      // An open port keeps this worker and the helper alive, so let go of it.
      clearTimeout(resting);
      resting = setTimeout(() => { if (!asked.size) { port?.disconnect(); port = null; } }, 15000);
    };
    const timer = setTimeout(() => done({ ok: false, error: 'offline' }), ms);
    try {
      const p = connect();
      asked.set(n, { port: p, done });
      p.postMessage({ ...message, n });
    } catch {
      port = null;
      done({ ok: false, error: 'offline' });
    }
  });
}

/** The program's settings, or the last known ones while it is closed. */
async function settings() {
  const kept = await chrome.storage.local.get({ app: { catch: true, minKB: 1024, skip: [], lang: '' }, off: false, skip: [] });
  const r = await call({ type: 'hello', browser: BROWSER }, 2500);
  if (r.ok) {
    void renew(r.version);
    const app = { catch: r.catch, minKB: r.minKB, skip: r.skip ?? [], lang: r.lang, sites: STORE ? {} : r.sites ?? {} };
    if (JSON.stringify(app) !== JSON.stringify(kept.app)) {
      await chrome.storage.local.set({ app });
      if (app.lang !== kept.app.lang) await menus(app.lang);
    }
    kept.app = app;
  }
  const lang = language(kept.app);
  return { ...kept.app, lang, off: kept.off, mine: kept.skip, skip: [...kept.app.skip, ...kept.skip], running: r.ok };
}

const older = (a, b) => a.localeCompare(b, 'en', { numeric: true }) < 0;
let taking = 0; // downloads that are being handed over
/**
 * An update of the program brings new files for the extension, but the browser
 * goes on with the old ones until somebody reloads it. That is done here, once
 * per version: the files may lie elsewhere and still be the old ones.
 */
async function renew(version) {
  if (BROWSER === 'Firefox' || !version || !older(chrome.runtime.getManifest().version, version)) return;
  if ((await chrome.storage.local.get({ renewed: '' })).renewed === version) return;
  if ((await chrome.management.getSelf()).installType !== 'development') return; // a store takes care of its own
  await chrome.storage.local.set({ renewed: version });
  const wait = () => (asked.size || taking ? setTimeout(wait, 1000) : chrome.runtime.reload());
  setTimeout(wait, 1000);
}

const host = (url) => { try { return new URL(url).hostname.toLowerCase(); } catch { return ''; } };

/** Does this address lead to a video of a site that the program can read? The same question as sites.Known in the program. */
function videoPage(url, sites) {
  try {
    const u = new URL(url);
    return /^https?:$/.test(u.protocol) && Object.entries(sites ?? {}).some(([site, path]) => (u.hostname === site || u.hostname.endsWith('.' + site)) && new RegExp(path).test(u.pathname));
  } catch {
    return false;
  }
}
let triedAt = 0;
/** The sites that the program can read. It is asked again only when it has never been reached. */
async function readable() {
  const known = async () => (await chrome.storage.local.get({ app: {} })).app.sites;
  const sites = await known();
  if (sites || Date.now() - triedAt < 20000) return sites ?? {};
  triedAt = Date.now();
  await settings();
  return await known() ?? {};
}

/** The user does not want to see us here. */
async function quiet(url) {
  const { app, off, skip } = await chrome.storage.local.get({ app: {}, off: false, skip: [] });
  return off || under(host(url), [...(app.skip ?? []), ...skip]);
}
const under = (name, sites) => sites.some((s) => { s = s.trim().toLowerCase().replace(/^\*?\./, ''); return s && (name === s || name.endsWith('.' + s)); });

// ---- what the browser sent -------------------------------------------------

// Request headers of the last requests, in memory only. A download needs the
// same cookies and referrer the browser used, or many servers refuse it.
const KEEP = new Set(['cookie', 'referer', 'authorization', 'user-agent', 'origin']);
const sent = new Map();

chrome.webRequest.onSendHeaders.addListener((d) => {
  const headers = {};
  for (const h of d.requestHeaders ?? []) if (KEEP.has(h.name.toLowerCase())) headers[h.name] = h.value;
  sent.delete(d.url);
  sent.set(d.url, { method: d.method, headers, tabId: d.tabId });
  if (sent.size > 250) sent.delete(sent.keys().next().value);
}, { urls: WEB, types: ['main_frame', 'sub_frame', 'other', 'media', 'object', 'xmlhttprequest'] }, ['requestHeaders', ...(BROWSER === 'Firefox' ? [] : ['extraHeaders'])]);

/** Builds the headers for a link the browser has not requested itself. */
async function headersFor(url, page) {
  const seen = sent.get(url);
  if (seen?.method === 'GET') return seen.headers;
  const headers = { 'User-Agent': navigator.userAgent };
  try {
    const top = host(page);
    const all = await chrome.cookies.getAll({ url, partitionKey: {} });
    const mine = all.filter((c) => {
      const site = host(c.partitionKey?.topLevelSite ?? '');
      return !site || top === site || top.endsWith('.' + site);
    });
    mine.sort((a, b) => b.path.length - a.path.length);
    if (mine.length) headers.Cookie = mine.map((c) => (c.name ? c.name + '=' : '') + c.value).join('; ');
  } catch { /* no access to this site's cookies */ }
  if (/^https?:/.test(page) && !(page.startsWith('https:') && url.startsWith('http:'))) {
    const from = new URL(page);
    headers.Referer = from.origin === new URL(url).origin ? from.href.split('#')[0] : from.origin + '/';
  }
  return headers;
}

// ---- taking over downloads -------------------------------------------------

/** The browser keeps its own copy until the program really has the file. */
async function handOver(item) {
  taking++;
  try {
    if (!(await take(item).catch(() => false))) return;
    await chrome.downloads.cancel(item.id).catch(() => {}); // it was gone already
    if (BROWSER === 'Firefox') await chrome.downloads.removeFile(item.id).catch(() => {}); // or complete
    await chrome.downloads.erase({ id: item.id }).catch(() => {});
  } finally {
    taking--;
  }
}
if (BROWSER === 'Firefox') {
  // It has no question before a download, only the news that one has begun.
  chrome.downloads.onCreated.addListener((item) => void handOver(item));
  // Nor does it know the size by then, but the server has said it.
  chrome.webRequest.onHeadersReceived.addListener((d) => {
    const s = sent.get(d.url);
    if (s) s.size = Number(d.responseHeaders?.find((h) => h.name.toLowerCase() === 'content-length')?.value) || 0;
  }, { urls: WEB, types: ['main_frame', 'sub_frame', 'other'] }, ['responseHeaders']);
} else {
  chrome.downloads.onDeterminingFilename.addListener((item, suggest) => {
    void handOver(item).finally(() => { try { suggest(); } catch { /* the download is gone */ } });
    return true;
  });
}

async function take(item) {
  const url = item.finalUrl || item.url;
  if (item.incognito || item.byExtensionId || !/^https?:/i.test(url)) return false;
  let seen = sent.get(url);
  // News of requests and of downloads come on different ways, so the first may be late.
  if (BROWSER === 'Firefox') for (let i = 0; seen?.size === undefined && i < 20; i++) { await new Promise((r) => { setTimeout(r, 50); }); seen = sent.get(url); }
  if (seen && seen.method !== 'GET') return false; // a form: the link alone does not lead to the file
  const size = Math.max(item.fileSize ?? -1, item.totalBytes ?? -1, seen?.size ?? -1);
  let page = item.referrer || '';
  if (seen?.tabId >= 0) page = (await chrome.tabs.get(seen.tabId).catch(() => null))?.url || page;
  const s = await settings();
  if (s.off || !s.catch || (size > 0 && size < s.minKB * 1024)) return false;
  if (under(host(url), s.skip) || under(host(page), s.skip)) return false;
  const r = await call({
    type: 'add', url, page, size: size > 0 ? size : -1, mime: item.mime,
    name: item.filename.split(/[\\/]/).pop(), headers: await headersFor(url, page),
  });
  return r.ok;
}

// ---- video -----------------------------------------------------------------

const key = (tabId) => 'tab' + tabId;
const media = async (tabId) => (await chrome.storage.session.get(key(tabId)))[key(tabId)] ?? [];
let line = Promise.resolve(); // changes to the lists happen one after another
const queue = (work) => (line = line.then(work, work));

chrome.webRequest.onHeadersReceived.addListener((d) => {
  if (d.tabId < 0 || (d.statusCode !== 200 && d.statusCode !== 206) || d.method !== 'GET') return;
  const head = (name) => d.responseHeaders?.find((h) => h.name.toLowerCase() === name)?.value ?? '';
  const type = head('content-type').toLowerCase();
  const u = new URL(d.url);
  const path = u.pathname.toLowerCase();
  const hls = type.includes('mpegurl') || type.includes('dash+xml') || /\.(m3u8|mpd)$/.test(path); // a list of pieces
  if (!hls) {
    if (!/^(video|audio)\//.test(type) || /mp2t|iso\.segment/.test(type) || /\.(ts|m4s|m4f|cmf[av])$/.test(path)) return;
    if (/(^|\.)googlevideo\.com$/.test(u.hostname)) return; // pieces that do not work as links
  }
  const size = Number(head('content-range').split('/')[1]) || Number(head('content-length')) || 0;
  // Players also fetch small pieces of video; those are not worth offering.
  if (!hls && size < (d.type === 'xmlhttprequest' ? 4 << 20 : 300 << 10)) return;
  const headers = sent.get(d.url)?.headers ?? {};
  void queue(async () => {
    const list = await media(d.tabId);
    if (list.some((m) => m.url === d.url)) return;
    const frame = await chrome.webNavigation.getFrame({ tabId: d.tabId, frameId: d.frameId }).catch(() => null);
    list.push({ url: d.url, hls, size, audio: type.startsWith('audio/'), frame: d.frameId, page: frame?.url ?? d.initiator ?? d.originUrl ?? '', headers });
    await chrome.storage.session.set({ [key(d.tabId)]: list.slice(-24) });
    await badge(d.tabId, true);
    await button(d.tabId, d.frameId);
  });
}, { urls: WEB, types: ['media', 'object', 'other', 'xmlhttprequest'] }, ['responseHeaders']);

async function badge(tabId, on) {
  try {
    await chrome.action.setBadgeBackgroundColor({ tabId, color: '#ffc940' });
    await chrome.action.setBadgeText({ tabId, text: on ? '▶' : '' });
  } catch { /* the tab is gone */ }
}
/** Puts the button into a frame, once the tab's own address allows it. */
async function button(tabId, frameId) {
  const tab = await chrome.tabs.get(tabId).catch(() => null);
  if (!tab || await quiet(tab.url ?? '')) return;
  await chrome.scripting.executeScript({ target: { tabId, frameIds: [frameId] }, files: ['overlay.js'] }).catch(() => {});
}
const forget = (tabId) => queue(async () => {
  await chrome.storage.session.remove(key(tabId));
  await badge(tabId, false);
});
/** A page of a site that the program can read: its video needs no detecting. */
const welcome = (d) => queue(async () => {
  if (!videoPage(d.url, await readable())) return;
  await badge(d.tabId, true);
  await button(d.tabId, d.frameId);
});
chrome.webNavigation.onCommitted.addListener((d) => { if (d.frameId === 0) void forget(d.tabId); });
chrome.webNavigation.onDOMContentLoaded.addListener((d) => void welcome(d));
chrome.webNavigation.onHistoryStateUpdated.addListener((d) => {
  if (d.frameId === 0) void forget(d.tabId);
  void welcome(d);
});
chrome.tabs.onRemoved.addListener((id) => void queue(() => chrome.storage.session.remove(key(id))));

const known = new Map(); // playlist -> { kids, height }

/** The video pages of known sites in a tab: the page itself, or players that are embedded in it. */
async function videoPages(tab, frame) {
  const sites = await readable();
  const frames = frame ? [frame] : [tab.url, ...((await chrome.webNavigation.getAllFrames({ tabId: tab.id }).catch(() => null)) ?? []).filter((f) => f.frameId).map((f) => f.url)];
  return [...new Set(frames)].filter((url) => videoPage(url, sites)).slice(0, 6).map((url) => ({ url, site: true, size: 0 }));
}

/** The videos of a tab. A playlist that belongs to another one is left out. */
async function choices(tab, frame) {
  const list = await media(tab.id);
  await Promise.all(list.filter((m) => m.hls).slice(0, 8).map(async (m) => {
    if (known.has(m.url)) return void Object.assign(m, known.get(m.url));
    m.kids = [];
    try {
      const text = await (await fetch(m.url, { credentials: 'include', signal: AbortSignal.timeout(4000) })).text();
      if (text.includes('<MPD')) {
        for (const [, link] of text.matchAll(/<BaseURL[^>]*>([^<]+)</g)) m.kids.push(new URL(link.trim().replaceAll('&amp;', '&'), m.url).href);
        m.height = Math.max(0, ...[...text.matchAll(/\bheight="(\d+)"/g)].map((x) => +x[1])) || undefined;
      }
      const rows = text.split(/\r?\n/);
      rows.forEach((row, i) => {
        const link = row.startsWith('#EXT-X-STREAM-INF') ? rows[i + 1] : row.startsWith('#EXT-X-MEDIA:') ? row.match(/URI="([^"]+)"/)?.[1] : '';
        if (link) m.kids.push(new URL(link.trim(), m.url).href);
        const tall = row.match(/RESOLUTION=\d+x(\d+)/);
        if (tall) m.height = Math.max(m.height ?? 0, +tall[1]);
      });
      known.set(m.url, { kids: m.kids, height: m.height });
    } catch { /* the program finds out by itself */ }
  }));
  const bare = (x) => x.split('?')[0];
  const kids = new Set(list.flatMap((m) => (m.kids ?? []).map(bare)));
  const shown = list.filter((m) => !kids.has(bare(m.url)));
  shown.sort((a, b) => (b.hls ? 1 : 0) - (a.hls ? 1 : 0) || (a.audio ? 1 : 0) - (b.audio ? 1 : 0) || b.size - a.size);
  return [...await videoPages(tab, frame), ...shown.slice(0, 8)];
}

// The program reads such a page by itself, as somebody who is not signed in.
const readPage = (url) => call({ type: 'add', url, video: true, size: -1 });

/** What the program has to know about a video of a tab. */
async function order(tab, url) {
  if (videoPage(url, await readable())) return { url, size: -1 };
  const m = (await media(tab.id)).find((x) => x.url === url);
  if (!m) return null;
  const title = (tab.title ?? '').replace(/\s+/g, ' ').trim().slice(0, 120);
  return { url, title, page: tab.url || m.page, size: -1, headers: { ...(await headersFor(url, m.page)), ...m.headers } };
}

/** Opens a video in the window of the program. */
async function pick(tab, url) {
  const o = await order(tab, url);
  return o ? call({ type: 'add', video: true, ...o }) : { ok: false, error: 'failed' };
}

/** Finds the qualities of a video, so that one can be chosen in the page. */
async function look(tab, url) {
  const o = await order(tab, url);
  if (!o) return { ok: false, error: 'failed' };
  const r = await call({ type: 'look', ...o }, 60000); // the program may have to start first
  // A page with many videos needs the window, and so does a program that is older than this question.
  if (!r.many && r.error !== 'unknown') return r;
  const shown = await pick(tab, url);
  return shown.ok ? { ok: true, opened: true } : shown;
}

// ---- links -----------------------------------------------------------------

function grab(selected) {
  const picked = selected ? getSelection() : null;
  return [...document.querySelectorAll('a[href]')].filter((a) => /^(https?|ftp|magnet):/i.test(a.href) && (!picked || picked.containsNode(a, true))).map((a) => a.href);
}
async function links(tabId, selected) {
  const frames = await chrome.scripting.executeScript({ target: { tabId, allFrames: true }, func: grab, args: [selected] }).catch(() => []);
  const all = [...new Set(frames.flatMap((f) => f.result ?? []))];
  return selected ? all : all.filter((x) => /^magnet:/i.test(x) || FILES.test(new URL(x).pathname));
}

async function menus(lang) {
  const t = words(lang);
  await chrome.contextMenus.removeAll();
  chrome.contextMenus.create({ id: 'link', title: t.link, contexts: ['link'] }); // patterns cannot name magnet links
  chrome.contextMenus.create({ id: 'media', title: t.media, contexts: ['image', 'video', 'audio'], targetUrlPatterns: WEB });
  chrome.contextMenus.create({ id: 'selection', title: t.selection, contexts: ['selection'] });
  chrome.contextMenus.create({ id: 'page', title: t.page, contexts: ['page'], documentUrlPatterns: WEB });
}
chrome.contextMenus.onClicked.addListener(async (info, tab) => {
  if (info.menuItemId === 'selection' || info.menuItemId === 'page') {
    const list = await links(tab.id, info.menuItemId === 'selection');
    return void warn(tab.id, list.length ? await call({ type: 'many', links: list }) : { ok: false });
  }
  const url = info.menuItemId === 'link' ? info.linkUrl : info.srcUrl;
  if (/^magnet:/i.test(url)) return void warn(tab.id, await call({ type: 'add', url, size: -1 }));
  if (!/^(https?|ftp):/i.test(url)) return void warn(tab.id, { ok: false });
  if (videoPage(url, await readable())) return void warn(tab.id, await readPage(url));
  const page = info.frameUrl || info.pageUrl || '';
  const m = { type: 'add', url, page, size: -1, headers: await headersFor(url, page) };
  if (/\.(m3u8|mpd)$/i.test(new URL(url).pathname)) return void warn(tab.id, await call({ ...m, video: true, title: tab.title }));
  let r = await call(m);
  // The server answered with something else: let the person see it and decide.
  if (!r.ok && r.error !== 'offline') r = await call({ ...m, ask: true });
  void warn(tab.id, r);
});
async function warn(tabId, r) {
  if (r.ok) return;
  await chrome.action.setBadgeBackgroundColor({ tabId, color: '#f58a78' }).catch(() => {});
  await chrome.action.setBadgeText({ tabId, text: '!' }).catch(() => {});
  setTimeout(async () => {
    const tab = await chrome.tabs.get(tabId).catch(() => null);
    if (tab) await badge(tabId, (await media(tabId)).length || (await videoPages(tab)).length);
  }, 6000);
}

// ---- popup and in-page button ----------------------------------------------

function brief(m) {
  let name = new URL(m.url).pathname.split('/').pop() || '';
  try { name = decodeURIComponent(name); } catch { /* keep it as it is */ }
  return { url: m.url, site: !!m.site, hls: !!m.hls, audio: !!m.audio, size: m.size, height: m.height ?? 0, name: name.slice(0, 80) };
}
const language = (app) => app.lang || (chrome.i18n.getUILanguage().startsWith('ar') ? 'ar' : 'en');
const answers = {
  async list(_, sender) {
    const { app } = await chrome.storage.local.get({ app: { lang: '' } });
    const lang = language(app);
    return { t: words(lang), rtl: lang === 'ar', items: (await choices(sender.tab, sender.frameId ? sender.url : sender.tab.url)).map(brief) };
  },
  look: (m, sender) => look(sender.tab, m.url),
  take: (m) => call({ type: 'take', url: m.url, token: m.token, choice: m.choice }),
  pick: (m, sender) => pick(sender.tab, m.url),
  async state(m) {
    const tab = await chrome.tabs.get(m.tabId);
    const s = await settings();
    const site = host(tab.url ?? '');
    return {
      t: words(s.lang), rtl: s.lang === 'ar', running: s.running, off: s.off, site, skipped: under(site, s.mine),
      items: (await choices(tab)).map(brief), links: (await links(tab.id, false)).length,
    };
  },
  pickIn: async (m) => pick(await chrome.tabs.get(m.tabId), m.url),
  links: async (m) => call({ type: 'many', links: await links(m.tabId, false) }),
  show: () => call({ type: 'show' }),
  off: async (m) => { await chrome.storage.local.set({ off: m.value }); return { ok: true }; },
  async site(m) {
    const { skip } = await chrome.storage.local.get({ skip: [] });
    await chrome.storage.local.set({ skip: m.value ? skip.filter((x) => x !== m.site) : [...new Set([...skip, m.site])] });
    return { ok: true };
  },
};
chrome.runtime.onMessage.addListener((m, sender, reply) => {
  const fromPage = (sender.origin ?? new URL(sender.url).origin) !== self.location.origin; // the button inside a web page
  if (!Object.hasOwn(answers, m?.type) || (fromPage && !['list', 'look', 'take', 'pick'].includes(m.type))) return false;
  answers[m.type](m, sender).then(reply, () => reply({ ok: false, error: 'failed' }));
  return true;
});

chrome.runtime.onInstalled.addListener(async () => { await menus((await settings()).lang); });
chrome.runtime.onStartup.addListener(() => void settings());
