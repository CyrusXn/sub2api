import DOMPurify from 'dompurify'
import { renderMarkdown } from './markdown'

// Markdown 链接本身没有 target，只对公告中的魔眼体验地址补上新窗口行为。
const magicEyePath = '/demos/magic-eye.html'
const purifier = DOMPurify(window)
purifier.setConfig({ ADD_ATTR: ['target'] })
purifier.addHook('afterSanitizeAttributes', node => {
  const href = node.getAttribute('href') ?? ''
  const isMagicEye = href === magicEyePath || href === `https://api.xnkaixin.eu.cc${magicEyePath}`
  const explicitBlank = node.getAttribute('target') === '_blank' && /^https?:\/\//i.test(href)
  if (node.tagName === 'A' && (isMagicEye || explicitBlank)) {
    node.setAttribute('target', '_blank')
    node.setAttribute('rel', 'noopener noreferrer')
  } else {
    node.removeAttribute('target')
  }
})

export function renderAnnouncementMarkdown(content: string): string {
  return content ? renderMarkdown(content, purifier) : ''
}
