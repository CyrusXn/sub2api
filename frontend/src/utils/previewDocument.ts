import DOMPurify from 'dompurify'

// 仅用于无权限 sandbox iframe，不能把返回值作为站内 HTML 插入。
export function safePreviewDocument(source: string, scrollable = false): string {
  const clean = DOMPurify.sanitize(source, {
    FORCE_BODY: true,
    USE_PROFILES: { html: true, svg: true, svgFilters: true },
    ADD_TAGS: ['use'],
    FORBID_TAGS: ['script', 'iframe', 'object', 'embed', 'foreignObject', 'base', 'meta', 'link', 'form', 'input', 'button', 'a', 'audio', 'video'],
    FORBID_ATTR: ['src', 'srcset', 'action', 'formaction', 'target'],
    RETURN_DOM_FRAGMENT: true
  })
  if (!clean) return ''
  // SVG 的本地 defs/use 引用不触发网络，必须保留；其它 URL 一律移除。
  for (const node of clean.querySelectorAll('*')) {
    for (const name of node.getAttributeNames()) {
      if (name === 'href' || name === 'xlink:href') {
        const local = node.namespaceURI === 'http://www.w3.org/2000/svg' && /^#[A-Za-z_][A-Za-z0-9_:.-]*$/.test(node.getAttribute(name) || '')
        if (!local) node.removeAttribute(name)
      }
    }
  }
  const container = document.createElement('div')
  container.append(clean)
  const policy = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src 'none'; script-src 'none'; connect-src 'none'; frame-src 'none'; form-action 'none'; base-uri 'none'"
  const overflow = scrollable ? 'auto' : 'hidden'
  const fit = scrollable && /^\s*(?:<\?xml[^>]*>\s*)?<svg\b/i.test(source)
    ? 'body{display:grid;place-items:center;min-height:100vh}body>svg{width:100%;height:100vh}' : ''
  return '<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="' + policy + '"><meta name="referrer" content="no-referrer"><style>html,body{margin:0;min-height:100%;overflow:' + overflow + '}svg{max-width:100%;height:auto}' + fit + '</style></head><body>' + container.innerHTML + '</body></html>'
}
