export type Status = 'queued' | 'running' | 'waiting' | 'paused' | 'done' | 'failed';

export interface Item {
  id: string; status: Status; name: string; url: string; host: string; page: string; dir: string; path: string;
  category: string; size: number; bytes: number; resumable: boolean; started: boolean; video: boolean; torrent: boolean; height: number;
  conns: number; limit: number; err: string; errHttp: number; errText: string;
  added: string; finished: string; retryAt: string; avgSpeed: number; order: number;
}

export interface Seg { s: number; p: number; e: number; v: number; on: boolean }

export interface Progress {
  id: string; bytes: number; size: number; speed: number; conns: number;
  segs?: Seg[]; parts?: number; total?: number; muxing?: boolean;
  preparing?: boolean; checking?: boolean; seeds?: number; up?: number;
}

export interface Settings {
  lang: 'ar' | 'en'; theme: 'system' | 'light' | 'dark'; dir: string; useCategories: boolean; maxActive: number; conns: number;
  limitOn: boolean; limit: number; ask: boolean; catch: boolean; peek: boolean; catchMinKB: number; skipSites: string[]; clipboard: boolean;
  notify: boolean; autostart: boolean; openTorrents: boolean; remote: boolean; proxy: { mode: 'system' | 'none' | 'manual' | 'pac'; url: string };
  schedule: { on: boolean; from: string; to: string; days: number[] }; ffmpeg: string; welcomed: boolean;
  uploadKB: number; http3: boolean; updates: boolean;
}

export interface Variant {
  url: string; audio?: string; width: number; height: number; bandwidth: number;
  size?: number; fps?: number; pick?: string; sound?: boolean; ext?: string; // of a video on a web page
}

export interface Probe {
  name: string; size: number; resumable: boolean; category: string; dir: string; page: boolean; variants: Variant[] | null;
  soundDir?: string; site?: string; seconds?: number; list?: { url: string; title: string }[];
  torrent?: { link: string; folder: boolean; files: { path: string; size: number }[] };
}

export interface Opened { url?: string; info?: Probe; err?: string; updated?: 'done' | 'failed' }

export interface Update {
  step: '' | 'ready' | 'loading' | 'installing'; version: string; notes: Record<string, string> | null; size: number; done: number; err: string; fresh: boolean;
}

export interface Boot {
  items: Item[]; settings: Settings; power: string; version: string; ffmpeg: string; browser: string;
  sites: Record<string, string>; tool: boolean; script: boolean; home: boolean; updates: boolean; update: Update;
}

export interface Ask { token: string; url: string; name: string; size: number; video: boolean }

export interface Message {
  items?: Item[]; removed?: string[]; progress?: Progress[]; settings?: Settings; finished?: Item; failed?: Item;
  powerIn?: number; power?: string; ask?: Ask; clip?: string; many?: string; ext?: string; grab?: GrabStatus;
  note?: { kind: 'added' | 'relinked'; id: string; name: string }; open?: Opened; update?: Update;
}

export interface AddRequest {
  url: string; mirrors?: string[]; name?: string; dir?: string; size?: number; conns?: number; limit?: number; hash?: string;
  stream?: { url: string; audio?: string; height?: number; site?: boolean; pick?: string; sound?: boolean; ext?: string };
  files?: number[]; later?: boolean; again?: boolean;
}

export interface ManyRequest {
  links: string[]; dir: string; page: string; later: boolean;
  videos?: boolean; titles?: string[]; height?: number; sound?: boolean;
}

export interface GrabRequest { url: string; depth: number; kinds: string[]; below: boolean }
export interface GrabStatus { pages: number; files: number; left: number }
export interface SiteLogin { site: string; user: string }
export interface Phone { on: boolean; links: string[]; error: boolean }

export interface AddResult { id: string; duplicate: string; relinked: boolean }
