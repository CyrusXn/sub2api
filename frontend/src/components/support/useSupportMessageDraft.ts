import { nextTick, ref, watch, type Ref } from 'vue'
import type { SupportMessage } from '@/api/support'

export function supportMessageBody(message: SupportMessage) {
  return message.has_image && message.body === '[图片]' ? '' : message.body
}

export function useSupportMessageDraft(text: Ref<string>, images: Ref<File[]>, context: () => unknown) {
  const composer = ref<HTMLTextAreaElement>()
  const quote = ref('')
  const draftError = ref('')
  let editVersion = 0
  watch(context, () => { editVersion++; clearQuote(); draftError.value = '' }, { flush: 'sync' })

  function focus() { void nextTick(() => composer.value?.focus()) }
  function clearQuote() { quote.value = '' }
  function cite(message: SupportMessage, imageLabel: string) {
    const original = supportMessageBody(message).trim()
    const excerpt = Array.from(original)
    quote.value = excerpt.length > 160 ? `${excerpt.slice(0, 160).join('')}…` : original || `[${imageLabel}]`
    draftError.value = ''
    focus()
  }
  function sendBody(body: string, useQuote: boolean) {
    if (!useQuote || !quote.value || (!body && !images.value.length)) return body
    return `${quote.value.split('\n').map(line => `> ${line}`).join('\n')}\n\n${body}`.trimEnd()
  }
  async function reedit(message: SupportMessage, loadImage: () => Promise<Blob>) {
    const version = ++editVersion
    const currentText = text.value
    const currentImages = images.value
    draftError.value = ''
    try {
      let image: File | undefined
      if (message.has_image) {
        const blob = await loadImage()
        if (!blob.size || !['image/png', 'image/jpeg'].includes(blob.type)) throw new Error('Invalid image')
        image = new File([blob], blob.type === 'image/png' ? 'image.png' : 'image.jpg', { type: blob.type })
      }
      if (version !== editVersion || currentText !== text.value || currentImages !== images.value) return
      const original = supportMessageBody(message)
      if ([original, currentText].filter(Boolean).join('\n').length > 1600) { draftError.value = 'messageTooLong'; return }
      text.value = [original, currentText].filter(Boolean).join('\n')
      if (image) images.value = [image, ...currentImages]
      focus()
    } catch { if (version === editVersion) draftError.value = 'imageLoadFailed' }
  }
  function cancelReedit() { editVersion++; draftError.value = '' }
  return { composer, quote, draftError, clearQuote, cite, sendBody, reedit, cancelReedit }
}
