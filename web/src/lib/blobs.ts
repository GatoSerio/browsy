// A blob: URL has Browsy's own origin: opened in a tab ("Open image in new
// tab"), an SVG or HTML blob runs its scripts as the signed-in user. So
// blob URLs are only ever made for raster pictures, with a type taken from
// the file's name against this list, never from the content or from
// whoever sent the file. Anything else is shown another way or not at all.
const RASTER: Record<string, string> = {
  jpg: 'image/jpeg',
  jpeg: 'image/jpeg',
  png: 'image/png',
  gif: 'image/gif',
  webp: 'image/webp',
  avif: 'image/avif',
  bmp: 'image/bmp',
}

const extOf = (name: string) => {
  const base = name.slice(name.lastIndexOf('/') + 1)
  const dot = base.lastIndexOf('.')
  return dot > 0 ? base.slice(dot + 1).toLowerCase() : ''
}

/** The picture type for a raster image's name, or undefined for anything else. */
export const rasterType = (name: string): string | undefined => RASTER[extOf(name)]

/** A blob: URL for a raster picture named name, or null when it isn't one. */
export function rasterUrl(data: BlobPart, name: string): string | null {
  const type = rasterType(name)
  return type ? URL.createObjectURL(new Blob([data], { type })) : null
}

/** A data: URL for an SVG picture: it has no origin of its own to run in, and
 * browsers refuse to open data: URLs as pages. Only for <img>, where SVG
 * never runs script anyway. */
export function svgDataUrl(bytes: Uint8Array): string {
  let bin = ''
  for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
  return 'data:image/svg+xml;base64,' + btoa(bin)
}

export const isSvg = (name: string) => extOf(name) === 'svg'
