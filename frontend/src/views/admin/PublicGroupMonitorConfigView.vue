<template>
  <AppLayout>
    <div class="space-y-4">
      <header class="card p-5">
        <h1 class="text-xl font-bold text-slate-900 dark:text-white">{{ t('nav.publicGroupMonitorConfig') }}</h1>
        <p class="mt-2 text-sm leading-relaxed text-slate-600 dark:text-slate-300">{{ tr('公开文字分组默认启用。优先读取真实请求，连续无样本达到设定时长才补发探针。智力检测须选择模型并填写间隔，探针和智力检测可能产生上游费用。', 'Public text groups are enabled by default. A catch-up probe runs after the configured time without traffic. Reasoning checks require an explicit model and interval. Both can incur upstream costs.') }}</p>
        <div class="mt-3 flex flex-wrap items-center justify-between gap-3">
          <RouterLink to="/channel-status" class="text-sm font-semibold text-teal-700 dark:text-teal-300">{{ tr('查看公开状态页 →', 'Open public status →') }}</RouterLink>
          <button type="button" class="btn btn-primary" :disabled="loading || failed || !rows.length || saving !== null" @click="save(rows)">{{ saving === 'all' ? tr('保存中…', 'Saving…') : tr('保存全部分组', 'Save all groups') }}</button>
        </div>
        <p v-if="batchMessage" class="mt-3 text-sm" role="status" :class="batchError ? 'text-red-600 dark:text-red-300' : 'text-indigo-700 dark:text-indigo-300'">{{ batchMessage }}</p>
      </header>
      <p v-if="loading || failed || !rows.length" class="card p-4 text-sm text-slate-600 dark:text-slate-300" role="status">{{ loading ? tr('正在读取配置…', 'Loading configuration…') : failed ? tr('无法读取监控配置。', 'Configuration is unavailable.') : tr('没有符合条件的公开文字分组。', 'No eligible public text groups.') }} <button v-if="failed" type="button" class="font-semibold text-teal-700 dark:text-teal-300" @click="load">{{ tr('重试', 'Retry') }}</button></p>
      <article v-for="row in rows" :key="row.group_id" class="card space-y-4 p-4 sm:p-5">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div><h2 class="font-bold text-slate-900 dark:text-white">{{ row.name }}</h2><p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ row.provider }}</p></div>
          <label class="flex items-center gap-2 text-sm font-medium"><input v-model="row.enabled" type="checkbox" class="h-4 w-4 rounded border-slate-300 text-teal-600" :disabled="saving !== null" />{{ tr('启用监控', 'Monitor this group') }}</label>
        </div>
        <div class="grid gap-3 sm:grid-cols-2 xl:grid-cols-[minmax(0,2fr)_minmax(0,2fr)_minmax(0,1fr)_minmax(0,1fr)_auto] xl:items-end">
          <div class="min-w-0">
            <span class="mb-1 block text-sm font-medium">{{ tr('探针模型', 'Probe model') }}</span>
            <Select :model-value="modelValue(row)" :options="options(row)" :searchable="true" :disabled="saving !== null" :aria-label="tr('探针模型', 'Probe model')" @update:model-value="setModel(row, String($event ?? ''))" />
          </div>
          <div class="min-w-0">
            <span class="mb-1 block text-sm font-medium">{{ tr('智力检测模型', 'Reasoning check model') }}</span>
            <Select :model-value="modelValue(row, true)" :options="options(row, true)" :searchable="true" :disabled="saving !== null" :aria-label="tr('智力检测模型', 'Reasoning check model')" @update:model-value="setModel(row, String($event ?? ''), true)" />
          </div>
          <label class="block text-sm font-medium">{{ tr('无请求补测（分钟）', 'Idle probe (minutes)') }}<input v-model="row.idle_minutes" type="number" min="10" max="1440" class="input mt-1 w-full" :disabled="saving !== null" /></label>
          <label class="block text-sm font-medium">{{ tr('智力检测（分钟，可留空）', 'Reasoning check (minutes, optional)') }}<input v-model="row.quizInterval" type="number" min="5" max="10080" class="input mt-1 w-full" :placeholder="tr('留空停用', 'Disabled when blank')" :disabled="saving !== null" /></label>
          <button type="button" class="btn btn-primary" :disabled="saving !== null" @click="save([row], row.group_id)">{{ saving === row.group_id ? tr('保存中…', 'Saving…') : tr('保存此分组', 'Save group') }}</button>
        </div>
        <p v-if="row.message" role="status" class="text-sm" :class="row.error ? 'text-red-600 dark:text-red-300' : 'text-teal-700 dark:text-teal-300'">{{ row.message }}</p>
      </article>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import { listGroupMonitorConfig, saveGroupMonitorConfig, saveGroupMonitorConfigs, type GroupMonitorConfig, type GroupMonitorConfigRow } from '@/api/publicGroupMonitor'

const { locale, t } = useI18n()
const tr = (zh: string, en: string) => locale.value.startsWith('zh') ? zh : en
type Row = GroupMonitorConfigRow & { quizInterval: number | ''; message?: string; error?: boolean }
const rows = ref<Row[]>([])
const loading = ref(true)
const failed = ref(false)
const saving = ref<number | 'all' | null>(null)
const batchMessage = ref('')
const batchError = ref(false)
const modelKey = (platform: string, model: string) => model ? `${platform}/${model}` : ''
const modelValue = (row: Row, quiz = false) => quiz ? modelKey(row.quiz_platform, row.quiz_model) : modelKey(row.platform, row.model)
function options(row: Row, quiz = false) {
  const selected = modelValue(row, quiz)
  const auto = row.models.find(model => model.available && model.unit_price != null)?.model ?? ''
  const unavailable = selected && !row.models.some(model => modelKey(model.platform, model.model) === selected)
  return [
    { value: '', label: quiz ? tr('不选择 · 不检测', 'None · disabled') : `${tr('自动选型 · 优先低单价', 'Auto · lowest unit price first')}${auto ? ` (${auto})` : ''}` },
    ...(unavailable ? [{ value: selected, label: `${quiz ? row.quiz_model : row.model} · ${tr('已移出目录', 'Removed from catalog')}` }] : []),
    ...row.models.map(model => ({ value: modelKey(model.platform, model.model), label: `${model.model} · ${model.platform}${model.available ? '' : ` · ${tr('暂不可调度', 'Unavailable')}`}` })),
  ]
}
function setModel(row: Row, value: string, quiz = false) {
  const option = row.models.find(model => modelKey(model.platform, model.model) === value)
  if (!option && value) return
  if (quiz) {
    row.quiz_model = option?.model ?? ''
    row.quiz_platform = option?.platform ?? ''
  } else {
    row.model = option?.model ?? ''
    row.platform = option?.platform ?? ''
  }
}
async function load() {
  failed.value = false
  loading.value = true
  try { rows.value = (await listGroupMonitorConfig()).map(row => ({ ...row, quizInterval: row.quiz_minutes || '' })) }
  catch { failed.value = true }
  finally { loading.value = false }
}
async function save(targets: Row[], singleId?: number) {
  if (saving.value !== null || !targets.length) return
  batchMessage.value = ''
  batchError.value = false
  const items: GroupMonitorConfig[] = []
  for (const row of targets) {
    row.error = false
    row.message = ''
    const idle = Number(row.idle_minutes)
    const quiz = Number(row.quizInterval)
    if (!Number.isInteger(idle) || idle < 10 || idle > 1440 || (row.quizInterval !== '' && (!Number.isInteger(quiz) || quiz < 5 || quiz > 10080))) {
      row.error = true
      row.message = tr('补测时长填 10–1440 分钟。智力检测填 5–10080 分钟，或留空。', 'Use 10–1440 minutes for idle time and 5–10080 minutes or blank for reasoning checks.')
    } else items.push({
      group_id: row.group_id, enabled: row.enabled, model: row.model, platform: row.platform,
      idle_minutes: idle, quiz_minutes: quiz, quiz_model: row.quiz_model, quiz_platform: row.quiz_platform,
    })
  }
  if (items.length !== targets.length) {
    if (singleId === undefined) {
      batchError.value = true
      batchMessage.value = tr('尚未保存，请先修正标记的分组。', 'Nothing saved. Fix the marked groups first.')
    }
    return
  }
  saving.value = singleId ?? 'all'
  try {
    if (singleId === undefined) {
      await saveGroupMonitorConfigs(items)
      batchMessage.value = tr(`已保存全部 ${items.length} 个分组`, `Saved all ${items.length} groups`)
    } else {
      await saveGroupMonitorConfig(items[0])
      targets[0].message = tr('配置已保存', 'Configuration saved')
    }
  } catch {
    const message = tr('保存失败，请检查模型与时长后重试。', 'Save failed. Check the model and intervals, then retry.')
    if (singleId === undefined) {
      batchError.value = true
      batchMessage.value = message
    } else {
      targets[0].error = true
      targets[0].message = message
    }
  } finally { saving.value = null }
}
onMounted(load)
</script>
