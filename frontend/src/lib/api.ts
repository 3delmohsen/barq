import type { AddRequest, AddResult, Boot, GrabRequest, ManyRequest, Message, Opened, Phone, Probe, Settings, SiteLogin, Update } from './types';

type Caller = (method: string, ...args: unknown[]) => Promise<any> & { cancel?: () => unknown };
let call: Caller;
let listen: (cb: (m: Message) => void) => void;

/** Connects to the Go side, or to a simulation when opened in a browser during development. */
export async function connect() {
  if (import.meta.env.DEV) {
    const mock = await import('./mock');
    call = mock.call;
    listen = mock.listen;
    return;
  }
  const runtime = '/wails/runtime.js'; // served by the program itself
  const { Call, Events } = await import(/* @vite-ignore */ runtime);
  call = (m, ...a) => Call.ByName('main.App.' + m, ...a);
  listen = (cb) => Events.On('barq', (e: { data: unknown }) => cb((Array.isArray(e.data) ? e.data[0] : e.data) as Message));
}

export const onMessage = (cb: (m: Message) => void) => listen(cb);

/** Errors arrive as "code|details". */
export class Oops extends Error {
  constructor(public code: string, public details: string) { super(code); }
}

const run = <T>(method: string, ...args: unknown[]): Promise<T> => answer(call(method, ...args));

/** Work that can take long and that nobody wants any more once its dialog is closed. */
export interface Job<T> { done: Promise<T>; stop: () => void }
function job<T>(method: string, ...args: unknown[]): Job<T> {
  const work = call(method, ...args);
  return { done: answer<T>(work), stop: () => void work.cancel?.() };
}

async function answer<T>(work: Promise<any>): Promise<T> {
  try {
    return await work;
  } catch (e) {
    const text = e instanceof Error ? e.message : String(e);
    const at = text.match(/([a-z_]+)\|([\s\S]*)/);
    throw new Oops(at ? at[1] : 'other', at ? at[2] : text);
  }
}

export const api = {
  boot: () => run<Boot>('Boot'),
  probe: (url: string, token = '') => job<Probe>('Probe', url, token),
  look: (url: string) => job<Probe>('Look', url),
  openTorrent: () => run<Probe | null>('OpenTorrent'),
  readTorrent: (base64: string) => run<Probe>('ReadTorrent', base64),
  inside: (id: string) => run<Probe>('Inside', id),
  opened: () => run<Opened | null>('Opened'),
  add: (r: AddRequest, token = '') => run<AddResult>('Add', r, token),
  forget: (token: string) => run<void>('Forget', token),
  expand: (text: string) => run<string[] | null>('Expand', text),
  addMany: (r: ManyRequest) => run<number>('AddMany', r),
  grab: (r: GrabRequest) => run<string[] | null>('Grab', r),
  stopGrab: () => run<void>('StopGrab'),
  login: (link: string, user: string, pass: string) => run<void>('Login', link, user, pass),
  logins: () => run<SiteLogin[]>('Logins'),
  forgetLogin: (site: string) => run<void>('ForgetLogin', site),
  phone: () => run<Phone>('Phone'),
  renewPhone: () => run<Phone>('RenewPhone'),
  pause: (ids: string[]) => run<void>('Pause', ids),
  resume: (ids: string[], now = false) => run<void>('Resume', now, ids),
  pauseAll: () => run<void>('PauseAll'),
  resumeAll: () => run<void>('ResumeAll'),
  restart: (id: string) => run<void>('Restart', id),
  remove: (ids: string[], files: boolean) => run<void>('Remove', files, ids),
  undo: (ids: string[]) => run<number>('Undo', ids),
  move: (id: string, before: string) => run<void>('Move', id, before),
  itemLimit: (id: string, bps: number) => run<void>('SetItemLimit', id, bps),
  relink: (id: string, url: string) => run<void>('Relink', id, url),
  hash: (id: string, algo: string) => run<string>('Hash', id, algo),
  openFile: (id: string) => run<void>('OpenFile', id),
  showFile: (id: string) => run<void>('ShowFile', id),
  openPage: (id: string) => run<void>('OpenPage', id),
  pickFolder: (start: string) => run<string>('PickFolder', start),
  settings: (s: Settings) => run<void>('SetSettings', s),
  power: (action: string) => run<void>('SetPower', action),
  copy: (text: string) => run<void>('Copy', text),
  paste: () => run<string>('Paste'),
  minimise: () => run<void>('Minimise'),
  maximise: () => run<void>('ToggleMaximise'),
  close: () => run<void>('CloseWindow'),
  quit: () => run<void>('Quit'),
  showMain: () => run<void>('ShowMain'),
  mini: () => run<void>('ToggleMini'),
  extensionFolder: () => run<string>('ExtensionFolder'),
  openExtensions: (browser: string) => run<void>('OpenExtensions', browser),
  openFolder: (path: string) => run<void>('OpenFolder', path),
  magnetOpener: () => run<{ mine: boolean; name: string }>('MagnetOpener'),
  chooseOpener: () => run<void>('ChooseOpener'),
  openAbout: (page: 'code' | 'problem' | 'privacy' | 'licenses') => run<void>('OpenAbout', page),
  checkUpdate: () => run<Update>('CheckUpdate'),
  installUpdate: () => run<void>('InstallUpdate'),
};
