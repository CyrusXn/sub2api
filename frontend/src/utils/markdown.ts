import DOMPurify from 'dompurify'
import { Marked, type MarkedExtension, type Tokens } from 'marked'
import katex from 'katex'
import 'katex/dist/katex.min.css'

// 在 Markdown 的反斜杠转义之前识别公式；代码块仍交给原有 tokenizer。
const mathExtension: MarkedExtension = {
  extensions: [
    {
      name: 'mathBlock', level: 'block',
      start: source => source.search(/\\\[|\$\$/),
      tokenizer(source) {
        const match = /^(?:\\\[([\s\S]+?)\\\]|\$\$([\s\S]+?)\$\$)(?:\n|$)/.exec(source)
        if (match) return { type: 'mathBlock', raw: match[0], text: match[1] ?? match[2], display: true }
      },
      renderer: token => renderMath(token)
    },
    {
      name: 'mathInline', level: 'inline',
      start: source => source.search(/\\\(|\$/),
      tokenizer(source) {
        const match = /^(?:\\\(([^\n]*?)\\\)|\$(?![\s$])([^\n$]*?[^\s$])\$(?!\d))/.exec(source)
        if (match) return { type: 'mathInline', raw: match[0], text: match[1] ?? match[2], display: false }
      },
      renderer: token => renderMath(token)
    }
  ]
}

const options = { async: false, gfm: true, breaks: true }
const markdown = new Marked(options, mathExtension)
// 仅允许图片标签交给净化器。其余原生标签按源码展示，公式的样式只来自 KaTeX。
const chatMarkdown = new Marked(options, mathExtension, {
  renderer: {
    html({ text }) {
      if (/^<img\s+[^>]*>\s*$/i.test(text)) return text
      return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
    }
  }
})

function renderMath(token: Tokens.Generic): string {
  return katex.renderToString(token.text, {
    displayMode: token.display, throwOnError: false, trust: false, strict: 'ignore', maxExpand: 200
  })
}

export function renderMarkdown(content: string, purifier = DOMPurify): string {
  const html = markdown.parse(content) as string
  return purifier.sanitize(html)
}

// 工作台和账号测试把作品交给隔离预览；其余文本不能把模型给出的页面样式带进本站。
export function renderChatMarkdown(content: string): string {
  const fragment = DOMPurify.sanitize(chatMarkdown.parse(content) as string, {
    RETURN_DOM_FRAGMENT: true,
    FORBID_TAGS: ['style', 'form', 'input', 'button', 'object', 'embed', 'video', 'audio', 'source', 'iframe', 'link', 'meta'],
    FORBID_ATTR: ['srcset', 'autofocus', 'target']
  })
  if (!fragment) return ''
  for (const link of fragment.querySelectorAll('a[href]')) {
    const url = link.getAttribute('href') || ''
    if (!/^https:\/\/[^\s?#]+\.(?:png|jpe?g|webp|gif|avif|svg)(?:[?#].*)?$/i.test(url) || link.querySelector('img')) continue
    const image = document.createElement('img')
    image.alt = link.textContent || ''
    image.setAttribute('src', url)
    link.replaceWith(image)
  }
  for (const image of fragment.querySelectorAll('img')) {
    const src = image.getAttribute('src') || ''
    if (!/^(?:https:\/\/|data:image\/(?:png|jpe?g|webp|gif|avif|svg\+xml)[;,])/i.test(src)) {
      image.replaceWith(image.alt)
      continue
    }
    for (const attr of image.getAttributeNames()) if (!['src', 'alt', 'title'].includes(attr)) image.removeAttribute(attr)
    image.setAttribute('referrerpolicy', 'no-referrer')
    image.setAttribute('loading', 'lazy')
    image.setAttribute('role', 'button')
    image.tabIndex = 0
  }
  const container = document.createElement('div')
  container.append(fragment)
  return container.innerHTML
}
