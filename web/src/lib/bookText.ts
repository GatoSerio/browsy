// The text of a chapter as one run of characters, to tell where something is
// whatever the size of the letters: a place is how many come before it.

// The pieces of text that count.
export function textNodes(root: Node): Text[] {
  const out: Text[] = []
  const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  for (let t = walk.nextNode() as Text | null; t; t = walk.nextNode() as Text | null) if (t.data.trim()) out.push(t)
  return out
}

export class BookText {
  private nodes: Text[] = []
  private starts: number[] = []
  readonly length: number

  constructor(private root: HTMLElement) {
    let n = 0
    for (const t of textNodes(root)) {
      this.nodes.push(t)
      this.starts.push(n)
      n += t.length
    }
    this.length = n
  }

  private at(offset: number): [Text, number] | null {
    if (!this.nodes.length) return null
    let lo = 0
    let hi = this.nodes.length - 1
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1
      if (this.starts[mid] <= offset) lo = mid
      else hi = mid - 1
    }
    return [this.nodes[lo], Math.min(Math.max(0, offset - this.starts[lo]), this.nodes[lo].length - 1)]
  }

  // Where a character is drawn. White space that isn't drawn has no place:
  // the next that does stands for it.
  rect(offset: number): DOMRect | null {
    const p = this.at(offset)
    if (!p) return null
    const [node, from] = p
    const r = document.createRange()
    for (let i = from; i < Math.min(node.length, from + 40); i++) {
      r.setStart(node, i)
      r.setEnd(node, i + 1)
      const box = r.getClientRects()[0]
      if (box && (box.width || box.height)) return box
    }
    return node.parentElement?.getBoundingClientRect() ?? null
  }

  // The passage between two offsets.
  range(from: number, to: number): Range | null {
    const a = this.at(from)
    const b = this.at(to - 1)
    if (!a || !b || to <= from) return null
    const r = document.createRange()
    r.setStart(...a)
    r.setEnd(b[0], b[1] + 1)
    return r
  }

  // The first character for which is() holds, where it holds for all after
  // it. length if for none.
  first(is: (r: DOMRect) => boolean): number {
    let lo = 0
    let hi = this.length
    while (lo < hi) {
      const mid = (lo + hi) >> 1
      const r = this.rect(mid)
      if (r && is(r)) hi = mid
      else lo = mid + 1
    }
    return lo
  }

  // The offset of a point of the page, such as where a selection starts.
  offsetOf(node: Node, offset: number): number | null {
    if (!this.root.contains(node)) return null
    const i = this.nodes.indexOf(node as Text)
    if (i >= 0) return this.starts[i] + offset
    // Before the first text that comes after the point.
    const r = document.createRange()
    r.setStart(node, offset)
    const j = this.nodes.findIndex((n) => r.comparePoint(n, 0) >= 0)
    return j < 0 ? this.length : this.starts[j]
  }

  // Some words from an offset on, starting with a whole one.
  excerpt(offset: number, max = 90): string {
    const p = this.at(offset)
    if (!p) return ''
    let i = this.nodes.indexOf(p[0])
    let s = ''
    const before = p[0].data.slice(0, p[1])
    s = p[0].data.slice(before.length)
    if (/\S$/.test(before) && /^\S/.test(s)) s = before.match(/\S+$/)![0] + s
    while (s.length < max * 2 && ++i < this.nodes.length) s += (this.nodes[i].parentElement === this.nodes[i - 1].parentElement ? '' : ' ') + this.nodes[i].data
    s = s.replace(/\u00ad/g, '').replace(/\s+/g, ' ').trim()
    return s.length > max ? s.slice(0, max).replace(/\s+\S*$/, '') + '…' : s
  }
}
