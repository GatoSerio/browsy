// Dialogs and menus open now, the last one on top. Escape closes only the
// top one, and the shortcuts of the page behind (Delete, Backspace, "/")
// wait until they are all closed.
const layers: object[] = []

export function openLayer(): { isTop: () => boolean; close: () => void } {
  const me = {}
  layers.push(me)
  return {
    isTop: () => layers[layers.length - 1] === me,
    close: () => {
      const i = layers.indexOf(me)
      if (i >= 0) layers.splice(i, 1)
    },
  }
}

export const layerOpen = () => layers.length > 0

// Stops the page behind from scrolling. The width of the scrollbar that
// goes is kept free, so nothing jumps sideways.
let locks = 0
let before = { overflow: '', padding: '' }
export function lockScroll() {
  const { style } = document.body
  if (locks++ === 0) {
    before = { overflow: style.overflow, padding: style.paddingRight }
    const bar = window.innerWidth - document.documentElement.clientWidth
    if (bar > 0) style.paddingRight = `${bar}px`
    style.overflow = 'hidden'
  }
  return () => {
    if (--locks === 0) {
      style.overflow = before.overflow
      style.paddingRight = before.padding
    }
  }
}
