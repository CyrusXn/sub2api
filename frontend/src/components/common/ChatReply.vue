<template>
  <div class="chat-reply">
    <template v-for="(part, index) in parts" :key="index">
      <div v-if="part.kind === 'markdown'" class="markdown-body" @click="openImage"
        @keydown.enter="openImage" @keydown.space="openImage" v-html="part.html" />
      <figure v-else class="my-3 overflow-hidden rounded-xl border border-indigo-200 dark:border-indigo-900">
        <button type="button" :data-preview="part.kind" class="block w-full text-left focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-indigo-500"
          @click="expanded = part">
          <span class="flex items-center justify-between bg-indigo-50/70 px-3 py-2 text-xs font-medium text-indigo-700 dark:bg-indigo-950/40 dark:text-indigo-300">
            {{ part.kind.toUpperCase() }} <span>{{ t('workspace.expandPreview') }} ↗</span>
          </span>
          <iframe class="pointer-events-none block h-56 w-full bg-white" sandbox="" referrerpolicy="no-referrer"
            loading="lazy" tabindex="-1" :title="part.kind" :srcdoc="part.html" />
        </button>
        <details class="border-t border-gray-200 text-xs dark:border-dark-600">
          <summary class="cursor-pointer px-3 py-2 text-gray-500 dark:text-gray-300">{{ t('workspace.viewSource') }}</summary>
          <pre class="max-h-80 overflow-auto whitespace-pre p-3"><code>{{ part.source }}</code></pre>
        </details>
      </figure>
    </template>
    <button v-for="(url, index) in images" :key="`image-${index}`" class="mr-2 mt-2 max-w-full cursor-zoom-in" type="button"
      @click="expanded = { kind: 'image', src: url, alt: t('workspace.previewTitle') }">
      <img :src="url" :alt="t('workspace.previewTitle')" loading="lazy" referrerpolicy="no-referrer" class="max-h-56 max-w-full rounded-xl object-contain" />
    </button>
    <BaseDialog v-if="expanded" :show="true" :title="t('workspace.previewTitle')" width="full"
      :z-index="100" close-on-click-outside @close="expanded = null">
      <img v-if="expanded.kind === 'image'" class="mx-auto max-h-[75vh] max-w-full object-contain" referrerpolicy="no-referrer"
        :src="expanded.src" :alt="expanded.alt" />
      <iframe v-else class="block h-[75vh] w-full bg-white" sandbox="" referrerpolicy="no-referrer"
        :title="expanded.kind" :srcdoc="expanded.html" />
    </BaseDialog>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { marked } from 'marked'
import BaseDialog from './BaseDialog.vue'
import { safePreviewDocument } from '@/utils/previewDocument'
import { renderChatMarkdown } from '@/utils/markdown'
import '@/styles/announcement-markdown.css'

type DocumentPart = { kind: 'html' | 'svg'; html: string; source: string }
type Part = DocumentPart | { kind: 'markdown'; html: string }
const props = defineProps<{ content: string; streaming?: boolean; images?: string[] }>()
const { t } = useI18n()
const expanded = ref<DocumentPart | { kind: 'image'; src: string; alt: string } | null>(null)
watch(() => [props.content, props.images], () => { expanded.value = null })

function openImage(event: Event) {
  const image = event.target
  if (!(image instanceof HTMLImageElement)) return
  event.preventDefault()
  expanded.value = { kind: 'image', src: image.src, alt: image.alt }
}

const parts = computed<Part[]>(() => {
  const result: Part[] = []
  const text = (raw: string) => {
    if (raw.trim()) result.push({ kind: 'markdown', html: renderChatMarkdown(raw) })
  }
  const preview = (source: string) => {
    const kind = /^\s*(?:<\?xml[^>]*>\s*)?<svg\b/i.test(source) ? 'svg' : 'html'
    result.push({ kind, source, html: safePreviewDocument(source, true) })
  }
  // 流式片段只展示文本，避免反复创建 iframe 或把截断的源码当成完成的作品。
  if (props.streaming || !/<(?:svg|html|!doctype\s+html)\b|(?:`{3,}|~{3,})\s*(?:html|svg)/i.test(props.content)) {
    text(props.content)
    return result
  }
  let pending = ''
  function flush() {
    let start = 0
    // 原始 HTML 可跨多个 Markdown 段落；只识别独立起行、已闭合的文档。
    for (const match of pending.matchAll(/^[ \t]*(?:<!doctype\s+html[^>]*>\s*)?<(html|svg)\b[^>]*>[\s\S]*?<\/\1\s*>/gim)) {
      text(pending.slice(start, match.index))
      preview(match[0])
      start = match.index + match[0].length
    }
    text(pending.slice(start))
    pending = ''
  }
  for (const token of marked.lexer(props.content)) {
    if (token.type !== 'code') { pending += token.raw; continue }
    flush()
    const source = token.text.trim()
    const language = token.lang?.split(/\s/)[0].toLowerCase() || ''
    const closed = /(?:^|\n)\s*(?:`{3,}|~{3,})\s*$/.test(token.raw)
    if (closed && ['html', 'htm', 'svg', 'xml', ''].includes(language) &&
      (/^(?:<\?xml[^>]*>\s*)?<svg\b[\s\S]*<\/svg\s*>$/i.test(source) ||
       /^(?:<!doctype\s+html[^>]*>\s*)?<html\b[\s\S]*<\/html\s*>$/i.test(source) ||
       (['html', 'htm'].includes(language) && /^<(?!html\b|!doctype|svg\b)/i.test(source) && /<\/\w+>$/i.test(source)))) {
      preview(source)
    } else text(token.raw)
  }
  flush()
  return result
})
</script>

<style scoped>
.chat-reply { min-width: 0; overflow-wrap: anywhere; white-space: normal; }
.markdown-body :deep(img) { display: block; max-width: min(100%, 22rem); max-height: 14rem; border-radius: .65rem; object-fit: contain; cursor: zoom-in; }
.markdown-body :deep(img:focus-visible) { outline: 2px solid #6366f1; outline-offset: 3px; }
</style>
