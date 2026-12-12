<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { splitSupportQuote } from './useSupportMessageDraft'

const props = defineProps<{ body: string; assistant?: boolean; own?: boolean; actionsDisabled?: boolean; canClaim?: boolean; manualUrl?: string }>()
const emit = defineEmits<{ navigate: []; handoff: []; trial: [] }>()
const { t } = useI18n()

// 兼容已有的文本引用协议；不把整条消息作为 Markdown 或 HTML 解析。
const parsed = computed(() => props.assistant ? { quote: '', text: props.body } : splitSupportQuote(props.body))
const bodyText = computed(() => parsed.value.text)

// 仅识别已知入口；不渲染模型提供的 HTML、Markdown 链接或任意 URL。
const actions = [
  { pattern: /模型广场|模型目录|\bModel (?:Plaza|Marketplace|Factory)\b|(?<![\w/.:-])\/model-factory(?![\w/?#.-])/i, to: '/model-factory', label: 'modelFactory.title' },
  { pattern: /转人工|\bTalk to a person\b/i, action: 'handoff', label: 'support.handoff' },
  { pattern: /(?:申领|申请|领取)体验额度|\b(?:Claim|Apply for) trial credit\b/i, action: 'trial' },
  { pattern: /使用手册|\b(?:User Guide|User Manual|Documentation)\b/i, action: 'manual' },
  { pattern: /首页|\b(?:Home page|Homepage)\b/i, to: '/home' },
  { pattern: /公告|\bAnnouncements\b/i, to: '/home#home-announcements' },
  { pattern: /控制台|\bDashboard\b/i, to: '/dashboard' },
  { pattern: /API 密钥|\bAPI Keys\b/i, to: '/keys' },
] as const
const actionMention = new RegExp(`([「“"]?(?:${actions.map(({ pattern }) => pattern.source).join('|')})[」”"]?)`, 'gi')
const linkParts = computed(() => {
  const parts = props.assistant ? bodyText.value.split(actionMention) : [bodyText.value]
  return parts.map((part, index) => {
    const text = part.replace(/^[「“"]|[」”"]$/g, '')
    const entry = index % 2 ? actions.find(({ pattern }) => pattern.test(text)) : undefined
    return { text: entry && 'label' in entry ? t(entry.label) : text, original: part, entry }
  })
})
</script>

<template>
  <blockquote v-if="parsed.quote" class="whitespace-pre-wrap break-words border-l-[3px] border-slate-500 pl-2 text-[0.8125rem] leading-5 text-slate-600 [overflow-wrap:anywhere]" :class="!own && 'dark:border-slate-400 dark:text-slate-300'">{{ parsed.quote }}</blockquote>
  <slot />
  <p v-if="bodyText" class="whitespace-pre-wrap break-words [overflow-wrap:anywhere]"><template v-for="({ text, original, entry }, index) in linkParts" :key="index"><RouterLink
    v-if="entry && 'to' in entry" :to="entry.to" class="support-chat-link" @click="emit('navigate')">{{ text }}</RouterLink><button
    v-else-if="entry?.action === 'handoff'" type="button" data-support-message-handoff class="support-chat-link" :disabled="actionsDisabled" @click="emit('handoff')">{{ text }}</button><button
    v-else-if="entry?.action === 'trial' && canClaim" type="button" data-support-message-trial class="support-chat-link" :disabled="actionsDisabled" @click="emit('trial')">{{ text }}</button><a
    v-else-if="entry?.action === 'manual' && manualUrl" :href="manualUrl" class="support-chat-link" target="_blank" rel="noopener noreferrer">{{ text }}</a><RouterLink
    v-else-if="entry?.action === 'manual'" to="/home#home-guide" class="support-chat-link" @click="emit('navigate')">{{ text }}</RouterLink><template v-else>{{ original }}</template></template></p>
</template>
