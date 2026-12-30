import { request } from '../../api'

const at = '/api/m/movies'

export type Film = { id: string; title: string; year?: number; disk: string; path: string; poster: string; seconds: number; position: number; seen: boolean }
export type Films = { films: Film[]; setUp: boolean; todo: number; reads: boolean }
export type Folder = { id: number; disk: string; path: string }
export type Shown = { device: string; app: string; ip: string; home: boolean }
export type Ask = { what: string; times: number }

export const moviesApi = {
  films: () => request<Films>('GET', `${at}/films`),
  folders: () => request<Folder[]>('GET', `${at}/admin/folders`),
  addFolder: (disk: string, path: string) => request<Folder[]>('POST', `${at}/admin/folders`, { disk, path }),
  removeFolder: (id: number) => request<Folder[]>('DELETE', `${at}/admin/folders/${id}`),
  unknown: () => request<Ask[]>('GET', `${at}/admin/unknown`),
  // Whether the TV gets through: asked without a login, as it does. What stands
  // before Browsy may want one of its own.
  open: async () => {
    const res = await fetch('/jellyfin/System/Info/Public', { credentials: 'omit', redirect: 'manual', cache: 'no-store' })
    return res.ok && !!res.headers.get('Content-Type')?.includes('json')
  },
  look: (code: string) => request<Shown>('POST', `${at}/code`, { code }),
  connect: (code: string) => request('POST', `${at}/code/connect`, { code }),
  app: (name: string) => request<{ username: string; password: string }>('POST', `${at}/apps`, { name }),
}
