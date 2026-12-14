<template>
  <AppLayout>
    <div class="space-y-4">
      <header class="card p-5">
        <h1 class="text-xl font-bold text-slate-900 dark:text-white">{{ t('nav.publicGroupMonitorConfig') }}</h1>
        <p class="mt-2 text-sm leading-relaxed text-slate-600 dark:text-slate-300">{{ tr('公开文字分组默认启用。优先读取真实请求，连续无样本达到设定时长才补发探针。智力检测须选择模型并填写间隔，探针和智力检测可能产生上游费用。', 'Public text groups are enabled by default. A catch-up probe runs after the configured time without traffic. Reasoning checks require an explicit model and interval. Both can incur upstream costs.') }}</p>
        <div class="mt-3 flex flex-wrap items-center justify-between gap-3">
          <RouterLink to="/channel-status" class="text-sm font-semibold text-teal-700 dark:text-teal-300">{{ tr('查看公开状态页 →', 'Open public status →') }}</RouterLink>
          <p class="text-sm text-slate-600 dark:text-slate-300" role="status">{{ saving ? tr('正在自动保存…', 'Saving…') : tr('配置变更自动保存', 'Changes save automatically') }}</p>
        </div>
        <div v-if="rows.length" class="mt-4 grid gap-3 sm:grid-cols-2">
          <label class="text-sm font-medium">{{ tr('分组名称', 'Group name') }}<input v-model="nameFilter" type="search" class="input mt-1 w-full" :placeholder="tr('搜索分组名称', 'Search group names')" /></label>
          <div><span class="mb-1 block text-sm font-medium">{{ tr('平台', 'Platform') }}</span><Select v-model="providerFilter" :options="providerOptions" :searchable="true" :aria-label="tr('按平台筛选', 'Filter by platform')" /></div>
        </div>
        <div v-if="rows.length" class="mt-4 flex flex-wrap items-center gap-3">
          <label class="flex items-center gap-2 text-sm"><input type="checkbox" :checked="allVisibleSelected" :disabled="batchSaving || !filteredRows.length" @change="selectVisible(($event.target as HTMLInputElement).checked)" />{{ tr('全选当前筛选结果', 'Select all filtered groups') }}</label>
          <span class="text-sm text-slate-500">{{ tr(`已选 ${selectedRows.length} 个分组`, `${selectedRows.length} groups selected`) }}</span>
          <button type="button" class="btn btn-secondary" :disabled="!selectedRows.length || batchSaving" @click="selectedIds = []">{{ tr('清空选择', 'Clear selection') }}</button>
          <button type="button" class="btn btn-primary" :disabled="!selectedRows.length || !!saving || batchSaving" @click="openBatch">{{ tr('批量编辑', 'Bulk edit') }}</button>
        </div>
        <p v-if="batchMessage && !batchOpen" class="mt-3 text-sm" role="status" :class="batchError ? 'text-red-600 dark:text-red-300' : 'text-indigo-700 dark:text-indigo-300'">{{ batchMessage }}</p>
      </header>
      <section v-if="priorityPlatforms.length || priorityLoadError" class="card p-5" :aria-label="tr('平台探针模型优先级', 'Probe model priority by platform')">
        <h2 class="font-bold text-slate-900 dark:text-white">{{ tr('平台探针模型优先级', 'Probe model priority by platform') }}</h2>
        <p class="mt-1 text-sm text-slate-600 dark:text-slate-300">{{ tr('探针使用自动选型时，按顺序选择分组可用的第一个模型。不支持就顺延；都不匹配时，从可用的最新代文字模型中选低单价。不影响手动指定的探针或智力检测。', 'Automatic probes select the first available group model in order. If none match, they choose a lower-priced model among available latest-generation text models. Manual probes and reasoning checks are unchanged.') }}</p>
        <p v-if="priorityLoadError" class="mt-3 text-sm text-red-600" role="alert">{{ tr('无法读取平台探针优先级，请刷新后重试。', 'Could not load probe model priorities. Refresh to retry.') }}</p>
        <template v-else>
          <div class="mt-3 grid gap-3 sm:grid-cols-2">
            <div>
              <span class="mb-1 block text-sm font-medium">{{ tr('路由平台', 'Routing platform') }}</span>
              <Select v-model="priorityPlatform" :options="priorityPlatforms" :searchable="true" :disabled="prioritySaving || priorityDirty" :aria-label="tr('选择探针平台', 'Select probe platform')" />
            </div>
            <div>
              <span class="mb-1 block text-sm font-medium">{{ tr('添加优先模型', 'Add a preferred model') }}</span>
              <Select :model-value="''" :options="priorityModelOptions" :placeholder="tr('搜索并添加模型', 'Search and add model')" :searchable="true" :disabled="prioritySaving || currentPriority.length >= 100 || !priorityModelOptions.length" :aria-label="tr('添加优先模型', 'Add a preferred model')" @update:model-value="addPriorityModel" />
            </div>
          </div>
          <ol v-if="currentPriority.length" class="mt-3 space-y-1.5">
            <li v-for="(id, index) in currentPriority" :key="id" class="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-slate-50 px-3 py-2 dark:bg-dark-800">
              <span class="break-all text-sm"><span class="mr-2 font-semibold text-indigo-700 dark:text-indigo-300">{{ index + 1 }}.</span>{{ id }}</span>
              <div class="flex flex-wrap gap-1.5">
                <button type="button" class="btn btn-secondary px-2 py-1 text-xs" :disabled="prioritySaving || index === 0" :aria-label="tr(`上移 ${id}`, `Move ${id} up`)" @click="movePriorityModel(index, -1)">{{ tr('上移', 'Up') }}</button>
                <button type="button" class="btn btn-secondary px-2 py-1 text-xs" :disabled="prioritySaving || index === currentPriority.length - 1" :aria-label="tr(`下移 ${id}`, `Move ${id} down`)" @click="movePriorityModel(index, 1)">{{ tr('下移', 'Down') }}</button>
                <button type="button" class="btn btn-secondary px-2 py-1 text-xs" :disabled="prioritySaving" :aria-label="tr(`移除 ${id}`, `Remove ${id}`)" @click="setPriority(currentPriority.filter(model => model !== id))">{{ tr('移除', 'Remove') }}</button>
              </div>
            </li>
          </ol>
          <p v-else class="mt-3 text-sm text-slate-500">{{ tr('未设置优先顺序，使用默认选型。', 'No priority configured. Using default selection.') }}</p>
          <div v-if="prioritySaving || priorityMessage" class="mt-3 flex flex-wrap items-center gap-2 text-sm" role="status">
            <span :class="priorityDirty ? 'text-red-600' : 'text-slate-600 dark:text-slate-300'">{{ prioritySaving ? tr('正在保存优先顺序…', 'Saving priorities…') : priorityMessage }}</span>
            <button v-if="priorityDirty && !prioritySaving" type="button" class="btn btn-secondary" @click="persistPriority">{{ tr('重试保存', 'Retry save') }}</button>
          </div>
        </template>
      </section>
      <p v-if="loading || failed || !rows.length" class="card p-4 text-sm text-slate-600 dark:text-slate-300" role="status">{{ loading ? tr('正在读取配置…', 'Loading configuration…') : failed ? tr('无法读取监控配置。', 'Configuration is unavailable.') : tr('没有符合条件的公开文字分组。', 'No eligible public text groups.') }} <button v-if="failed" type="button" class="font-semibold text-teal-700 dark:text-teal-300" @click="load">{{ tr('重试', 'Retry') }}</button></p>
      <p v-if="rows.length && !filteredRows.length" class="card p-4 text-sm" role="status">{{ tr('没有匹配的分组。', 'No matching groups.') }}</p>
      <article v-for="row in filteredRows" :key="row.group_id" class="card space-y-4 p-4 sm:p-5">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="flex items-center gap-3"><input v-model="selectedIds" type="checkbox" :value="row.group_id" :disabled="batchSaving" :aria-label="tr(`选择 ${row.name}`, `Select ${row.name}`)" /><div><h2 class="font-bold text-slate-900 dark:text-white">{{ row.name }}</h2><p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ row.provider }}</p></div></div>
          <label class="flex items-center gap-2 text-sm font-medium"><input v-model="row.enabled" @change="enqueue(row)" type="checkbox" class="h-4 w-4 rounded border-slate-300 text-teal-600" :disabled="batchSaving" />{{ tr('启用监控', 'Monitor this group') }}</label>
        </div>
        <div class="grid gap-3 sm:grid-cols-2 xl:grid-cols-[minmax(0,2fr)_minmax(0,2fr)_minmax(0,1fr)_minmax(0,1fr)] xl:items-end">
          <div class="min-w-0">
            <span class="mb-1 block text-sm font-medium">{{ tr('探针模型', 'Probe model') }}</span>
            <Select :model-value="modelValue(row)" :options="options(row)" :searchable="true" :disabled="batchSaving" :aria-label="tr('探针模型', 'Probe model')" @update:model-value="setModel(row, String($event ?? ''))" />
          </div>
          <div class="min-w-0">
            <span class="mb-1 block text-sm font-medium">{{ tr('智力检测模型', 'Reasoning check model') }}</span>
            <Select :model-value="modelValue(row, true)" :options="options(row, true)" :searchable="true" :disabled="batchSaving" :aria-label="tr('智力检测模型', 'Reasoning check model')" @update:model-value="setModel(row, String($event ?? ''), true)" />
          </div>
          <label class="block text-sm font-medium">{{ tr('无请求补测（分钟）', 'Idle probe (minutes)') }}<input v-model="row.idleMinutes" @change="enqueue(row)" @keydown.enter.prevent="enqueue(row)" type="number" min="10" max="1440" class="input mt-1 w-full" :disabled="batchSaving" /></label>
          <label class="block text-sm font-medium">{{ tr('智力检测（分钟，可留空）', 'Reasoning check (minutes, optional)') }}<input v-model="row.quizInterval" @change="enqueue(row)" @keydown.enter.prevent="enqueue(row)" type="number" min="5" max="10080" class="input mt-1 w-full" :placeholder="tr('留空停用', 'Disabled when blank')" :disabled="batchSaving" /></label>

        </div>
        <p v-if="row.message || saving === row.group_id" role="status" class="text-sm" :class="row.error ? 'text-red-600 dark:text-red-300' : 'text-teal-700 dark:text-teal-300'">{{ saving === row.group_id ? tr('保存中…', 'Saving…') : row.message }} <button v-if="row.error" type="button" class="ml-2 underline" :disabled="batchSaving" @click="enqueue(row)">{{ tr('重试保存', 'Retry save') }}</button></p>
      </article>
    </div>
    <BaseDialog :show="batchOpen" :title="tr(`批量编辑 ${selectedRows.length} 个分组`, `Edit ${selectedRows.length} groups`)" width="wide" @close="closeBatch">
      <p class="mb-4 text-sm text-slate-500">{{ tr('仅应用填写或勾选的字段；模型选项取自所选分组的共同目录。', 'Only specified fields change. Model choices are shared by all selected groups.') }}</p>
      <div class="grid gap-4 sm:grid-cols-2">
        <div><span class="mb-1 block text-sm font-medium">{{ tr('探针模型', 'Probe model') }}</span><Select v-model="batchProbe" :options="batchOptions(false)" :searchable="true" :disabled="batchSaving" :aria-label="tr('批量探针模型', 'Bulk probe model')" /></div>
        <div><span class="mb-1 block text-sm font-medium">{{ tr('智力检测模型', 'Reasoning check model') }}</span><Select v-model="batchQuiz" :options="batchOptions(true)" :searchable="true" :disabled="batchSaving" :aria-label="tr('批量智力检测模型', 'Bulk reasoning check model')" /></div>
        <label class="text-sm font-medium">{{ tr('无请求补测（分钟）', 'Idle probe (minutes)') }}<input v-model="batchIdle" type="number" min="10" max="1440" class="input mt-1 w-full" :disabled="batchSaving" :placeholder="tr('留空不修改', 'Leave blank to keep')" /></label>
        <div>
          <label class="flex items-center gap-2 text-sm font-medium"><input v-model="batchEditQuizTime" type="checkbox" :disabled="batchSaving" />{{ tr('修改智力检测间隔（分钟）', 'Change reasoning interval (minutes)') }}</label>
          <input v-model="batchQuizTime" type="number" min="5" max="10080" class="input mt-1 w-full" :disabled="!batchEditQuizTime || batchSaving" :aria-label="tr('智力检测间隔', 'Reasoning check interval')" :placeholder="tr('勾选后留空会停用', 'If checked, blank disables checks')" />
        </div>
      </div>
      <p v-if="batchError" class="mt-3 text-sm text-red-600 dark:text-red-300" role="alert">{{ batchMessage }}</p>
      <template #footer><div class="flex justify-end gap-3"><button type="button" class="btn btn-secondary" :disabled="batchSaving" @click="closeBatch">{{ tr('取消', 'Cancel') }}</button><button type="button" class="btn btn-primary" :disabled="batchSaving || !batchHasChanges" @click="applyBatch">{{ batchSaving ? tr('保存中…', 'Saving…') : tr('应用并保存', 'Apply and save') }}</button></div></template>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import { listGroupMonitorConfig, listGroupMonitorProbePriority, saveGroupMonitorConfig, saveGroupMonitorConfigs, saveGroupMonitorProbePriority, type GroupMonitorConfig, type GroupMonitorConfigRow, type GroupMonitorProbePriority } from '@/api/publicGroupMonitor'

const { locale, t } = useI18n()
const tr = (zh: string, en: string) => locale.value.startsWith('zh') ? zh : en
type Row = GroupMonitorConfigRow & { idleMinutes: number | ''; quizInterval: number | ''; message?: string; error?: boolean }
const rows = ref<Row[]>([])
const loading = ref(true)
const failed = ref(false)
const saving = ref<number | null>(null)
const batchSaving = ref(false)
const batchOpen = ref(false)
const nameFilter = ref('')
const providerFilter = ref('')
const selectedIds = ref<number[]>([])
const priority = ref<GroupMonitorProbePriority>({})
const priorityPlatform = ref('')
const prioritySaving = ref(false)
const priorityDirty = ref(false)
const priorityLoadError = ref(false)
const priorityMessage = ref('')
let activePriority: Promise<void> | undefined
const priorityPlatforms = computed(() => [...new Set([
  ...Object.keys(priority.value), ...rows.value.flatMap(row => row.models.map(model => model.platform)),
])].sort().map(value => ({ value, label: value })))
const currentPriority = computed(() => priority.value[priorityPlatform.value] ?? [])
const priorityModelOptions = computed(() => [...new Set(rows.value.flatMap(row => row.models
  .filter(model => model.platform === priorityPlatform.value && !currentPriority.value.includes(model.model)).map(model => model.model)),
)].sort().map(value => ({ value, label: value })))
watch(priorityPlatform, () => { priorityMessage.value = '' })

function addPriorityModel(value: string | number | null) {
  if (typeof value === 'string' && priorityModelOptions.value.some(option => option.value === value)) {
    setPriority([...currentPriority.value, value])
  }
}
function movePriorityModel(index: number, offset: number) {
  const updated = [...currentPriority.value]
  const to = index + offset
  if (to < 0 || to >= updated.length) return
  ;[updated[index], updated[to]] = [updated[to], updated[index]]
  setPriority(updated)
}
function setPriority(models: string[]) {
  if (!priorityPlatform.value || prioritySaving.value) return
  priority.value = { ...priority.value, [priorityPlatform.value]: models }
  priorityDirty.value = true
  persistPriority()
}
function persistPriority() {
  if (activePriority || !priorityDirty.value) return
  const platform = priorityPlatform.value
  const models = [...currentPriority.value]
  prioritySaving.value = true
  activePriority = (async () => {
    try {
      await saveGroupMonitorProbePriority(platform, models)
      priorityDirty.value = false
      priorityMessage.value = tr('优先顺序已保存', 'Priorities saved')
    } catch {
      priorityMessage.value = saveFailure()
      return
    }
    try {
      const fresh = new Map((await listGroupMonitorConfig()).map(row => [row.group_id, row.auto_probe]))
      for (const row of rows.value) if (fresh.has(row.group_id)) row.auto_probe = fresh.get(row.group_id)
    } catch {
      priorityMessage.value = tr('优先顺序已保存，刷新后查看各分组的自动选型。', 'Priorities saved. Refresh to see the automatic choice for each group.')
    }
  })().finally(() => { prioritySaving.value = false; activePriority = undefined })
}
const keep = '__keep__'
const batchProbe = ref(keep)
const batchQuiz = ref(keep)
const batchIdle = ref<number | ''>('')
const batchEditQuizTime = ref(false)
const batchQuizTime = ref<number | ''>('')
const batchHasChanges = computed(() => batchProbe.value !== keep || batchQuiz.value !== keep || batchIdle.value !== '' || batchEditQuizTime.value)
const providerOptions = computed(() => [
  { value: '', label: tr('所有平台', 'All platforms') },
  ...[...new Set(rows.value.map(row => row.provider))].sort().map(value => ({ value, label: value })),
])
const filteredRows = computed(() => rows.value.filter(row =>
  row.name.toLowerCase().includes(nameFilter.value.trim().toLowerCase()) && (!providerFilter.value || row.provider === providerFilter.value),
))
const selectedRows = computed(() => rows.value.filter(row => selectedIds.value.includes(row.group_id)))
const allVisibleSelected = computed(() => filteredRows.value.length > 0 && filteredRows.value.every(row => selectedIds.value.includes(row.group_id)))
function selectVisible(checked: boolean) {
  const visible = filteredRows.value.map(row => row.group_id)
  selectedIds.value = checked ? [...new Set([...selectedIds.value, ...visible])] : selectedIds.value.filter(id => !visible.includes(id))
}
const batchMessage = ref('')
const batchError = ref(false)
const modelKey = (platform: string, model: string) => model ? `${platform}/${model}` : ''
const modelValue = (row: Row, quiz = false) => quiz ? modelKey(row.quiz_platform, row.quiz_model) : modelKey(row.platform, row.model)
function options(row: Row, quiz = false) {
  const selected = modelValue(row, quiz)
  const auto = row.auto_probe?.model
  const unavailable = selected && !row.models.some(model => modelKey(model.platform, model.model) === selected)
  return [
    { value: '', label: quiz ? tr('不选择 · 不检测', 'None · disabled') : `${tr('自动选型', 'Automatic selection')} · ${auto || tr('暂无可用模型', 'No model available')}` },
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
  enqueue(row)
}
async function load() {
  failed.value = false
  loading.value = true
  try {
    const [configs, priorities] = await Promise.all([listGroupMonitorConfig(), listGroupMonitorProbePriority().catch(() => { priorityLoadError.value = true; return {} })])
    rows.value = configs.map(row => ({ ...row, idleMinutes: row.idle_minutes, quizInterval: row.quiz_minutes || '' }))
    priority.value = priorities
    priorityPlatform.value = priorityPlatforms.value[0]?.value ?? ''
    for (const row of rows.value) saved.set(row.group_id, JSON.stringify(snapshot(row)))
  }
  catch { failed.value = true }
  finally { loading.value = false }
}
const saved = new Map<number, string>()
const pending = new Map<number, Row>()
let activeSave: Promise<void> | undefined
let activeBatch: Promise<void> | undefined
const saveFailure = () => tr('保存失败，请重试。', 'Save failed. Please retry.')
const intervalError = () => tr('补测填 10–1440 分钟。智力检测填 5–10080 分钟，或留空。', 'Use 10–1440 minutes for idle time and 5–10080 minutes or blank for reasoning checks.')

function snapshot(row: Row): GroupMonitorConfig {
  return {
    group_id: row.group_id, enabled: row.enabled, model: row.model, platform: row.platform,
    idle_minutes: row.idleMinutes === '' ? 0 : row.idleMinutes,
    quiz_minutes: row.quizInterval === '' ? 0 : row.quizInterval, quiz_model: row.quiz_model, quiz_platform: row.quiz_platform,
  }
}
function valid(config: GroupMonitorConfig) {
  return Number.isInteger(config.idle_minutes) && config.idle_minutes >= 10 && config.idle_minutes <= 1440 &&
    Number.isInteger(config.quiz_minutes) && (config.quiz_minutes === 0 || config.quiz_minutes >= 5 && config.quiz_minutes <= 10080)
}
function isDirty(row: Row) { return saved.get(row.group_id) !== JSON.stringify(snapshot(row)) }

// 每次提交一个快照；请求期间可继续编辑，同一分组的新值不会被旧请求覆盖。
async function savePending() {
  for (const [id, row] of pending) {
    pending.delete(id)
    const config = snapshot(row)
    if (!isDirty(row)) { row.error = false; row.message = ''; continue }
    if (!valid(config) || row.quizInterval === 0) { row.error = true; row.message = intervalError(); continue }
    saving.value = id
    row.error = false
    row.message = ''
    try {
      await saveGroupMonitorConfig(config)
      saved.set(id, JSON.stringify(config))
      if (!isDirty(row)) row.message = tr('配置已保存', 'Configuration saved')
    } catch {
      row.error = true
      row.message = saveFailure()
    } finally { saving.value = null }
  }
}
function enqueue(row: Row) {
  pending.set(row.group_id, row)
  activeSave ??= Promise.resolve().then(async () => {
    try { while (pending.size) await savePending() }
    finally { activeSave = undefined }
  })
}
async function flush() {
  for (const row of rows.value.filter(isDirty)) enqueue(row)
  while (activeSave) await activeSave
  return !rows.value.some(isDirty)
}

function batchOptions(quiz: boolean) {
  const [first, ...others] = selectedRows.value
  return [
    { value: keep, label: tr('不修改', 'Keep unchanged') },
    { value: '', label: quiz ? tr('清空模型', 'Clear model') : tr('自动选型', 'Automatic selection') },
    ...(first?.models ?? []).filter(model => others.every(row => row.models.some(other => other.platform === model.platform && other.model === model.model)))
      .map(model => ({ value: modelKey(model.platform, model.model), label: `${model.model} · ${model.platform}` })),
  ]
}
function openBatch() {
  batchProbe.value = batchQuiz.value = keep
  batchIdle.value = batchQuizTime.value = ''
  batchEditQuizTime.value = false
  batchError.value = false
  batchMessage.value = ''
  batchOpen.value = true
}
function closeBatch() { if (!batchSaving.value) batchOpen.value = false }
function applyBatch() {
  if (!batchHasChanges.value || batchSaving.value) return
  batchSaving.value = true
  activeBatch = saveBatch().finally(() => { batchSaving.value = false; activeBatch = undefined })
}
async function saveBatch() {
  batchError.value = true
  if (!await flush()) {
    batchMessage.value = tr('请先修正或重试未保存的单项配置。', 'Fix or retry unsaved group edits first.')
    return
  }
  const targets = selectedRows.value
  const configs = targets.map(row => {
    const config = snapshot(row)
    for (const [quiz, key] of [[false, batchProbe.value], [true, batchQuiz.value]] as const) {
      if (key === keep) continue
      const option = row.models.find(model => modelKey(model.platform, model.model) === key)
      if (quiz) { config.quiz_model = option?.model ?? ''; config.quiz_platform = option?.platform ?? '' }
      else { config.model = option?.model ?? ''; config.platform = option?.platform ?? '' }
    }
    if (batchIdle.value !== '') config.idle_minutes = batchIdle.value
    if (batchEditQuizTime.value) config.quiz_minutes = batchQuizTime.value === '' ? 0 : batchQuizTime.value
    return config
  })
  if (!configs.every(valid) || (batchEditQuizTime.value && batchQuizTime.value === 0)) { batchMessage.value = intervalError(); return }
  try {
    await saveGroupMonitorConfigs(configs)
    targets.forEach((row, i) => {
      const config = configs[i]
      Object.assign(row, config, { idleMinutes: config.idle_minutes, quizInterval: config.quiz_minutes || '', message: '', error: false })
      saved.set(row.group_id, JSON.stringify(config))
    })
    batchError.value = false
    batchMessage.value = tr(`已保存 ${configs.length} 个分组`, `Saved ${configs.length} groups`)
    batchOpen.value = false
  } catch { batchMessage.value = saveFailure() }
}

function warnOnUnload(event: BeforeUnloadEvent) {
  if (batchSaving.value || priorityDirty.value || rows.value.some(isDirty)) { event.preventDefault(); event.returnValue = '' }
}
onBeforeRouteLeave(async () => {
  await activeBatch
  await activePriority
  if (await flush() && !priorityDirty.value) return true
  return window.confirm(tr('有配置未保存，确定离开吗？', 'Some configuration did not save. Leave anyway?'))
})
onMounted(() => { window.addEventListener('beforeunload', warnOnUnload); void load() })
onUnmounted(() => window.removeEventListener('beforeunload', warnOnUnload))
</script>
