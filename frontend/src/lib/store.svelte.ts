import { SvelteSet } from 'svelte/reactivity';
import { api, Oops, onMessage } from './api';
import { errorText, locale, t, type Key } from './i18n.svelte';
import type { Ask, GrabStatus, Item, Message, Opened, Probe, Progress, Settings, Update } from './types';

export type Dialog =
  | { kind: 'add'; url: string; ask?: Ask; info?: Probe }
  | { kind: 'many'; text: string; page?: string }
  | { kind: 'grab'; url: string }
  | { kind: 'login'; id: string }
  | { kind: 'relink'; id: string };

export interface Toast { id: number; text: string; detail?: string; action?: string; run?: () => void; bad?: boolean; undo?: string[] }

const POINTS = 120; // one minute, two samples per second

class Store {
  items = $state.raw<Map<string, Item>>(new Map());
  progress = $state.raw<Map<string, Progress>>(new Map());
  settings = $state.raw<Settings>({} as Settings);
  history = $state.raw<number[]>(Array(POINTS).fill(0));
  view = $state<'list' | 'settings'>('list');
  section = $state('s_general');
  dialog = $state.raw<Dialog | null>(null);
  toasts = $state.raw<Toast[]>([]);
  selected = new SvelteSet<string>();
  power = $state('');
  powerIn = $state(0);
  version = $state('');
  ffmpeg = $state('');
  browser = $state('');
  grab = $state.raw<GrabStatus | null>(null);
  tool = $state(false); // yt-dlp is there
  script = $state(false); // and a program that runs JavaScript for it
  home = $state(false); // Barq has a page on GitHub
  updates = $state(false); // new versions have a place to come from
  update = $state.raw<Update | null>(null); // null until somebody has asked

  running = $derived([...this.items.values()].filter((i) => i.status === 'running'));
  speed = $derived(this.running.reduce((n, i) => n + (this.progress.get(i.id)?.speed ?? 0), 0));
  /** Bytes left in everything that is moving, or -1 if a size is unknown. */
  left = $derived(this.running.reduce((n, i) => {
    const p = this.progress.get(i.id);
    if (p?.preparing) return n; // for a few seconds, and nothing is known about it yet
    return n < 0 || !p || p.size <= 0 ? -1 : n + p.size - p.bytes;
  }, 0));
}

export const store = new Store();

let toastId = 0;
export function toast(v: Omit<Toast, 'id'>, ms = 5000) {
  const id = ++toastId;
  store.toasts = [...store.toasts.slice(-3), { id, ...v }];
  setTimeout(() => dismiss(id), ms);
}
export const dismiss = (id: number) => { store.toasts = store.toasts.filter((x) => x.id !== id); };

/** Runs an action and shows a readable message if it fails. */
export async function attempt<T>(work: Promise<T>): Promise<T | undefined> {
  try {
    return await work;
  } catch (e) {
    toast({ text: errorText(e instanceof Oops ? e.code : 'other'), bad: true });
  }
}

function theme() {
  const want = store.settings.theme;
  const dark = want === 'dark' || (want === 'system' && matchMedia('(prefers-color-scheme: dark)').matches);
  document.documentElement.dataset.theme = dark ? 'dark' : 'light';
}

function applySettings(s: Settings) {
  store.settings = s;
  locale.lang = s.lang;
  document.documentElement.lang = s.lang;
  document.documentElement.dir = s.lang === 'ar' ? 'rtl' : 'ltr';
  theme();
}

export const change = (patch: Partial<Settings>) => {
  const next = { ...store.settings, ...patch };
  const before = store.settings;
  applySettings(next); // show it at once
  return api.settings(next).catch((e) => {
    applySettings(before);
    toast({ text: errorText(e instanceof Oops ? e.code : 'other'), bad: true });
  });
};

function receive(m: Message) {
  if (m.items || m.removed) {
    const next = new Map(store.items);
    let prog: Map<string, Progress> | null = null;
    for (const i of m.items ?? []) {
      next.set(i.id, i);
      if (i.status !== 'running' && store.progress.has(i.id)) (prog ??= new Map(store.progress)).delete(i.id);
    }
    for (const id of m.removed ?? []) {
      next.delete(id);
      store.selected.delete(id);
    }
    store.items = next;
    if (prog) store.progress = prog;
  }
  if (m.progress) {
    const next = new Map(store.progress);
    for (const p of m.progress) if (store.items.get(p.id)?.status === 'running') next.set(p.id, p);
    store.progress = next;
  }
  if (m.settings) applySettings(m.settings);
  store.powerIn = m.powerIn ?? (m.progress || m.items ? 0 : store.powerIn);
  if (m.power) store.power = m.power;
  if (m.ext !== undefined) store.browser = m.ext;
  if (m.grab) store.grab = m.grab;
  if (m.update) store.update = m.update;
  if (new URLSearchParams(location.search).has('mini')) return;
  if (m.ask) store.dialog = { kind: 'add', url: m.ask.url, ask: m.ask };
  if (m.many) openAdd(m.many);
  if (m.open) opened(m.open);
  if (m.update?.fresh) newer(m.update);
  if (m.clip) {
    const url = m.clip;
    toast({ text: t('clip'), detail: decodeName(url), action: t('download'), run: () => openAdd(url) }, 9000);
  }
  if (m.note) toast({ text: t(m.note.kind), detail: m.note.name, action: t('details'), run: () => reveal(m.note!.id) });
  if (m.finished) {
    const id = m.finished.id;
    toast({ text: t('finished'), detail: m.finished.name, action: t('open'), run: () => void attempt(api.openFile(id)) });
  }
  if (m.failed) toast({ text: errorText(m.failed.err), detail: m.failed.name, action: t('details'), run: () => reveal(m.failed!.id), bad: true }, 9000);
}

const newer = (u: Update) => toast({ text: t('updNew'), detail: u.version, action: t('details'), run: () => { store.view = 'settings'; store.section = 's_about'; } }, 12000);

export const isMagnet = (url: string) => /^magnet:\?/i.test(url);

let videoPages: [string, RegExp][] = [];
/** The same question as sites.Known in the program. */
export function isVideoPage(url: string) {
  try {
    const u = new URL(url);
    return /^https?:$/.test(u.protocol) && videoPages.some(([site, path]) => (u.hostname === site || u.hostname.endsWith('.' + site)) && path.test(u.pathname));
  } catch {
    return false;
  }
}

export function decodeName(url: string) {
  try {
    const u = new URL(url);
    if (isMagnet(url)) return u.searchParams.get('dn') ?? '';
    return decodeURIComponent(u.pathname.split('/').pop() || url);
  } catch {
    return url;
  }
}

export function reveal(id: string) {
  store.view = 'list';
  store.selected.clear();
  store.selected.add(id);
  requestAnimationFrame(() => document.getElementById('i-' + id)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }));
}

export const isLink = (text: string) => /^((https?|ftp):\/\/|magnet:\?)/i.test(text);

export function openAdd(text: string) {
  const urls = text.split(/\s+/).filter(isLink);
  if (!urls.length) return false;
  store.dialog = urls.length > 1 || (!isMagnet(urls[0]) && /\[\d+-\d+\]/.test(urls[0])) ? { kind: 'many', text: urls.join('\n') } : { kind: 'add', url: urls[0] };
  return true;
}

/** Shows what a .torrent file holds. */
export function openTorrent(info?: Probe | null) {
  if (info?.torrent) store.dialog = { kind: 'add', url: info.torrent.link, info };
}
export async function dropTorrent(file: File) {
  if (file.size > 16 << 20) return void toast({ text: errorText('bt_bad'), detail: file.name, bad: true });
  const bytes = new Uint8Array(await file.arrayBuffer());
  let text = '';
  for (let i = 0; i < bytes.length; i += 0x8000) text += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  openTorrent(await attempt(api.readTorrent(btoa(text))));
}

function opened(o: Opened) {
  if (o.updated) toast(o.updated === 'done' ? { text: t('updDone'), detail: store.version } : { text: t('updBack'), bad: true }, 9000);
  else if (o.err) toast({ text: errorText(o.err), bad: true });
  else if (o.info) openTorrent(o.info);
  else if (o.url) openAdd(o.url);
}

export function remove(ids: string[], files: boolean) {
  if (!ids.length) return;
  void attempt(api.remove(ids, files));
  const name = store.items.get(ids[0])?.name;
  toast({
    text: t('removed'), detail: files ? t('removedFile') : ids.length === 1 ? name : String(ids.length),
    action: t('undo'), undo: ids, run: () => void api.undo(ids),
  }, 9000);
}

export const ids = (...s: Item['status'][]) => [...store.items.values()].filter((i) => s.includes(i.status)).map((i) => i.id);

export async function start() {
  const b = await api.boot();
  store.items = new Map(b.items.map((i) => [i.id, i]));
  store.version = b.version;
  store.ffmpeg = b.ffmpeg;
  store.browser = b.browser;
  store.power = b.power;
  store.tool = b.tool;
  store.script = b.script;
  store.home = b.home;
  store.updates = b.updates;
  if (b.update.step) store.update = b.update;
  videoPages = Object.entries(b.sites).map(([site, path]) => [site, new RegExp(path)]);
  applySettings(b.settings);
  matchMedia('(prefers-color-scheme: dark)').addEventListener('change', theme);
  onMessage(receive);
  if (!new URLSearchParams(location.search).has('mini')) {
    void api.opened().then((o) => { if (o) opened(o); }, () => {});
    if (b.update.step === 'ready') newer(b.update); // found before this window was there
  }
  setInterval(() => {
    if (store.speed > 0 || store.history.some((x) => x > 0)) store.history = [...store.history.slice(1), store.speed];
  }, 500);
}

export type { Key };
