import { nextTick, ref, watch, type Ref } from 'vue'
import type { SupportMessage } from '@/api/support'

export function supportMessageBody(message: SupportMessage) {
  return message.has_image && message.body === '[图片]' ? '' : message.body
}

export function supportImageCount(message: SupportMessage) {
  return message.image_count ?? (message.has_image ? 1 : 0)
}

// 保留历史文本引用协议，并独立渲染引用、附件和正文。
export function splitSupportQuote(body: string) {
  const matched = body.match(/^((?:>[^\S\n]?[^\n]*\n)*>[^\S\n]?[^\n]*)(?:\n\n([\s\S]*))?$/)
  return matched ? { quote: matched[1].replace(/^> ?/gm, ''), text: matched[2] ?? '' } : { quote: '', text: body }
}

export function useSupportMessageDraft(text: Ref<string>, images: Ref<File[]>, context: () => unknown) {
  const composer = ref<HTMLTextAreaElement>()
  const quote = ref('')
  const draftError = ref('')
  const reedited = ref(new Set<number>())
  let editVersion = 0
  watch(context, () => { editVersion++; clearQuote(); draftError.value = '' }, { flush: 'sync' })

  function focus() { void nextTick(() => composer.value?.focus()) }
  function clearQuote() { quote.value = '' }
  function cite(message: SupportMessage, imageLabel: string) {
    const { text: original } = splitSupportQuote(supportMessageBody(message).trim())
    const excerpt = Array.from(original)
    quote.value = excerpt.length > 160 ? `${excerpt.slice(0, 160).join('')}…` : original || `[${imageLabel}]`
    draftError.value = ''
    focus()
  }
  function sendBody(body: string, useQuote: boolean) {
    if (!useQuote || !quote.value || (!body && !images.value.length)) return body
    return `${quote.value.split('\n').map(line => `> ${line}`).join('\n')}\n\n${body}`.trimEnd()
  }
  async function reedit(message: SupportMessage, loadImage: (index: number) => Promise<Blob>) {
    if (reedited.value.has(message.id)) return
    reedited.value.add(message.id)
    const version = ++editVersion
    const currentText = text.value
    const currentImages = images.value
    const currentQuote = quote.value
    draftError.value = ''
    try {
      const restored = await Promise.all(Array.from({ length: supportImageCount(message) }, async (_, index) => {
        const blob = await loadImage(index)
        if (!blob.size || !['image/png', 'image/jpeg'].includes(blob.type)) throw new Error('Invalid image')
        return new File([blob], blob.type === 'image/png' ? 'image.png' : 'image.jpg', { type: blob.type })
      }))
      if (version !== editVersion || currentText !== text.value || currentImages !== images.value || currentQuote !== quote.value) {
        reedited.value.delete(message.id)
        return
      }
      const original = splitSupportQuote(supportMessageBody(message))
      const combined = [original.text, currentText].filter(Boolean).join('\n')
      if (combined.length > 1600) { draftError.value = 'messageTooLong'; reedited.value.delete(message.id); return }
      text.value = combined
      if (!currentQuote) quote.value = original.quote
      if (restored.length) images.value = [...restored, ...currentImages]
      focus()
    } catch {
      reedited.value.delete(message.id)
      if (version === editVersion) draftError.value = 'imageLoadFailed'
    }
  }
  function cancelReedit() { editVersion++; draftError.value = '' }
  function takeDraft(clearImages: () => void) {
    const savedText = text.value
    const savedImages = images.value
    const savedQuote = quote.value
    text.value = ''
    clearQuote()
    clearImages()
    return () => {
      text.value = savedText
      images.value = savedImages
      quote.value = savedQuote
    }
  }
  return { composer, quote, draftError, clearQuote, cite, sendBody, reedit, reedited, cancelReedit, takeDraft }
}
