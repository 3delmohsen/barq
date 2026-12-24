import { t } from './i18n.svelte';

const units = ['B', 'KB', 'MB', 'GB', 'TB'];

export function parts(n: number): [string, string] {
  if (!(n > 0)) return ['0', 'KB'];
  let i = 0;
  while (n >= 1000 && i < units.length - 1) { n /= 1024; i++; }
  return [n >= 100 || i < 1 ? n.toFixed(0) : n >= 10 ? n.toFixed(1) : n.toFixed(2), units[i]];
}

export const size = (n: number) => (n < 0 ? '' : parts(n).join(' '));
export const speed = (n: number) => parts(n).join(' ') + '/s';

export function duration(sec: number): string {
  if (!isFinite(sec) || sec < 0 || sec > 30 * 86400) return '';
  sec = Math.ceil(sec);
  const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
  if (d) return `${d} ${t('u_d')} ${h} ${t('u_h')}`;
  if (h) return `${h} ${t('u_h')} ${m} ${t('u_m')}`;
  if (m) return m >= 10 ? `${m} ${t('u_m')}` : `${m} ${t('u_m')} ${s} ${t('u_s')}`;
  return `${s} ${t('u_s')}`;
}

export function when(iso: string): string {
  const d = new Date(iso), now = new Date();
  const time = d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' });
  return d.toDateString() === now.toDateString() ? time : `${d.getDate()}/${d.getMonth() + 1}` + (d.getFullYear() !== now.getFullYear() ? `/${d.getFullYear()}` : '');
}

export function ext(name: string): string {
  const m = name.match(/\.([a-z0-9]{1,5})$/i);
  return m ? m[1].toUpperCase() : '';
}

export const percent = (done: number, all: number) => (all > 0 ? Math.min(100, (done / all) * 100) : 0);
