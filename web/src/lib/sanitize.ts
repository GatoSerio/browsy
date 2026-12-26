import DOMPurify from 'dompurify'

// HTML from users' files (Markdown, notebook outputs, EPUB chapters) shown
// inside Browsy's own pages. Besides scripts, event handlers, iframes and
// forms, it may not style itself: no style attributes or tags, and no
// classes but the few Browsy's own Markdown adds. Otherwise a file could
// use the app's own CSS classes ("fixed inset-0 z-50 ...") to draw a fake
// "sign in again" screen over the whole app. The containers (.md, .nb-html,
// .book in index.css) also keep anything inside from painting outside
// them. Links open in a new tab; check boxes can't be ticked.
const purify = DOMPurify(window)

purify.addHook('afterSanitizeAttributes', (node) => {
  if (node.tagName === 'A' && node.getAttribute('href')) {
    node.setAttribute('target', '_blank')
    node.setAttribute('rel', 'noopener noreferrer')
  }
  if (node.tagName === 'INPUT') node.setAttribute('disabled', '')
})

// The classes Browsy's Markdown renderer adds: [[wiki links]] and code
// blocks' language.
const keepClass = (tag: string, c: string) => (tag === 'A' && (c === 'wikilink' || c === 'missing')) || (tag === 'CODE' && /^language-[\w#+.-]+$/.test(c))

purify.addHook('uponSanitizeAttribute', (node, data) => {
  if (data.attrName !== 'class') return
  const keep = data.attrValue.split(/\s+/).filter((c) => keepClass(node.nodeName, c))
  if (keep.length) data.attrValue = keep.join(' ')
  else data.keepAttr = false
})

const forbidTags = ['style', 'link', 'form', 'iframe', 'frame', 'frameset', 'object', 'embed', 'script', 'dialog', 'meta', 'base']
// popover elements are drawn above the whole page, outside any container.
const forbidAttr = ['style', 'popover', 'popovertarget', 'popovertargetaction', 'autofocus']

export type CleanOptions = { forbidTags?: string[]; forbidAttr?: string[] }

export function cleanHtml(html: string, o: CleanOptions = {}): string {
  return purify.sanitize(html, { FORBID_TAGS: [...forbidTags, ...(o.forbidTags ?? [])], FORBID_ATTR: [...forbidAttr, ...(o.forbidAttr ?? [])] })
}

export function cleanHtmlFragment(html: string, o: CleanOptions = {}): DocumentFragment | null {
  return purify.sanitize(html, {
    RETURN_DOM_FRAGMENT: true,
    FORBID_TAGS: [...forbidTags, ...(o.forbidTags ?? [])],
    FORBID_ATTR: [...forbidAttr, ...(o.forbidAttr ?? [])],
  })
}
