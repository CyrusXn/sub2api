import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import ChatReply from '../ChatReply.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

describe('对话作品', () => {
  it('原始文档支持空行与 SVG 本地引用，流式阶段不挂载预览', async () => {
    const content = '请看：\n<svg>\n<defs><circle id="wheel" /></defs>\n\n<use href="#wheel"/>\n</svg>\n\n结束'
    const view = mount(ChatReply, { props: { content, streaming: true } })
    expect(view.find('iframe,svg').exists()).toBe(false)
    await view.setProps({ streaming: false })
    expect(view.get('iframe').attributes('srcdoc')).toContain('href="#wheel"')
    expect(view.get('details code').text()).toContain('<circle id="wheel"')
    expect(view.text()).toContain('结束')
    view.unmount()
  })

  it('截断代码、普通代码不误渲染，HTML 样式仅存在于隔离文档', () => {
    const content = '```js\n<svg></svg>\n```\n```html\n<style>h1{color:red}</style><h1>海报</h1>\n```\n```svg\n<svg><circle/>'
    const view = mount(ChatReply, { props: { content } })
    expect(view.findAll('iframe')).toHaveLength(1)
    expect(view.get('iframe').attributes('srcdoc')).toContain('h1{color:red}')
    expect(view.find('style,svg').exists()).toBe(false)
    expect(view.findAll('.markdown-body pre')).toHaveLength(2)
    view.unmount()
  })

  it('保留公式、图片链接和内嵌图片，禁止原始样式、事件和不安全图片地址', () => {
    const content = '$x^2$\n\nhttps://example.org/image.jpg\n\n<img src="data:image/png;base64,QUJD" style="position:fixed" onerror="bad()">\n\n![无效](javascript:bad)\n\n<style>body{display:none}</style>'
    const view = mount(ChatReply, { props: { content } })
    expect(view.find('.katex').exists()).toBe(true)
    expect(view.findAll('img')).toHaveLength(2)
    expect(view.find('style,img[style],img[onerror]').exists()).toBe(false)
    expect(view.get('img').attributes('referrerpolicy')).toBe('no-referrer')
    view.unmount()
  })
})
