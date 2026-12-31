<template>
  <section data-tour="key-form-group" :aria-busy="pending" :data-valid="!validationError" class="space-y-4">
    <fieldset data-tour="key-form-provider">
      <legend class="input-label">{{ t('keys.route.platforms') }}</legend>
      <div class="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4">
        <label
          v-for="provider in providers"
          :key="provider.value"
          class="relative min-w-0"
          :class="provider.count === 0 ? 'cursor-not-allowed' : 'cursor-pointer'"
        >
          <input
            type="checkbox"
            name="key-provider"
            :value="provider.value"
            v-model="selectedProviders"
            :disabled="provider.count === 0 && !selectedProviders.includes(provider.value)"
            class="peer sr-only"
          />
          <span
            class="flex h-full items-center gap-2 rounded-xl border border-gray-200 bg-white px-3 py-2.5 pr-5 transition-colors peer-checked:border-indigo-500 peer-checked:bg-indigo-50/60 peer-checked:ring-1 peer-checked:ring-indigo-500 peer-focus-visible:outline peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-indigo-500 peer-disabled:opacity-40 dark:border-dark-600 dark:bg-dark-800 dark:peer-checked:border-indigo-500 dark:peer-checked:bg-indigo-500/10"
            :class="provider.count > 0 && 'hover:border-indigo-300 dark:hover:border-indigo-700'"
          >
            <span class="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg" :class="platformBadgeLightClass(provider.value)" aria-hidden="true">
              <PlatformIcon :platform="provider.value" size="lg" />
            </span>
            <span class="min-w-0 break-words text-xs font-semibold text-gray-800 dark:text-gray-100 sm:text-sm">{{ provider.label }}</span>
          </span>
          <span
            v-if="selectedProviders.includes(provider.value)"
            class="absolute right-1.5 top-1.5 flex h-4 w-4 items-center justify-center rounded-full bg-indigo-500 text-white"
            aria-hidden="true"
          >
            <Icon name="check" size="xs" :stroke-width="3" />
          </span>
        </label>
      </div>
      <p class="mt-2 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ groups.length ? t('keys.route.platformHint') : t('common.noGroupsAvailable') }}</p>
    </fieldset>
    <div role="tablist" :aria-label="t('keys.route.title')" class="flex rounded-xl bg-gray-100 p-1 dark:bg-dark-900">
      <button v-for="tab in modes" :key="tab" type="button" role="tab" :aria-selected="mode === tab"
        :data-tour="`route-${tab}`" class="flex flex-1 items-center justify-center gap-2 rounded-lg py-2 text-sm font-semibold"
        :class="mode === tab ? 'bg-white text-indigo-700 shadow-sm dark:bg-dark-700 dark:text-indigo-300' : 'text-gray-500 dark:text-gray-400'"
        @click="mode = tab">
        <Icon :name="tab === 'smart' ? 'sparkles' : 'dragHandle'" size="sm" />{{ t(`keys.route.${tab}`) }}
      </button>
    </div>
    <div v-if="mode === 'smart'" class="space-y-3" role="tabpanel">
      <div class="grid grid-cols-3 gap-2">
        <button v-for="(option, id) in routingPreferences" :key="id" type="button" :aria-pressed="preference === id"
          :data-pref="id" class="relative flex flex-col items-center gap-2 rounded-xl border px-1 py-3 text-sm font-semibold focus-visible:outline-offset-4"
          :class="[option.text, preference === id ? [option.selected, option.tint, 'ring-1'] : [option.hover, 'border-gray-200 dark:border-dark-600']]"
          @click="preference = id">
          <span class="grid h-8 w-8 place-items-center rounded-[10px] bg-gradient-to-br text-white shadow-sm" :class="option.emblem">
            <Icon :name="option.icon" :stroke-width="1.8" aria-hidden="true" />
          </span>
          {{ t(`keys.route.${id}`) }}
          <Icon v-if="preference === id" name="check" size="sm" :stroke-width="2.5" class="absolute right-2 top-2" aria-hidden="true" />
        </button>
      </div>
      <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t(`keys.route.${preference}Hint`) }} {{ t('keys.route.dynamic') }}</p>
      <details :open="filtersOpen" class="rounded-xl border border-gray-200 dark:border-dark-600" @toggle="filtersOpen = ($event.target as HTMLDetailsElement).open">
        <summary class="cursor-pointer px-3 py-2.5 text-sm font-medium text-indigo-700 dark:text-indigo-300">{{ t(crossModel ? 'keys.route.allowlistFilters' : 'keys.route.filters') }}<span v-if="filterCount"> · {{ filterCount }}</span></summary>
        <div class="grid gap-3 px-3 pb-3 sm:grid-cols-2">
          <p id="route-models-hint" class="text-xs leading-5 text-gray-500 dark:text-gray-400 sm:col-span-2">{{ t(crossModel ? 'keys.route.modelAllowlistHint' : 'keys.route.models') }}</p>
          <div>
            <label class="input-label" for="route-models">{{ modelLabel }}</label>
            <Select id="route-models" v-model="required" :loading="pending && !modelOptions.length" multiple clearable :searchable="true" :options="modelOptions" :aria-label="modelLabel" aria-describedby="route-models-hint" :placeholder="t('keys.route.any')">
              <template #option="{ option, selected }">
                <div
                  v-if="option.kind === 'group'"
                  class="-mx-4 -my-2.5 flex flex-1 items-center gap-2 border-l-[3px] border-indigo-500 bg-indigo-50 px-3 py-2 text-[13px] font-bold normal-case tracking-normal text-indigo-800 dark:border-indigo-400 dark:bg-indigo-950 dark:text-indigo-200"
                >
                  <PlatformIcon :platform="option.platform" size="md" aria-hidden="true" />
                  {{ option.label }}
                  <span class="h-px flex-1 bg-indigo-200 dark:bg-indigo-800" aria-hidden="true" />
                </div>
                <template v-else>
                  <span class="select-option-label pl-3">{{ option.label }}</span>
                  <Icon v-if="selected" name="check" size="sm" class="text-indigo-500 dark:text-indigo-300" />
                </template>
              </template>
            </Select>
          </div>
          <div>
            <label class="input-label" for="route-excluded">{{ t('keys.route.excluded') }}</label>
            <Select id="route-excluded" v-model="excluded" multiple clearable :searchable="true" :options="options" :aria-label="t('keys.route.excluded')" :placeholder="t('keys.route.none')" />
          </div>
          <div class="grid grid-cols-2 gap-3 [&_input]:mt-1.5">
            <label class="input-label mb-0">{{ t('keys.route.min') }}<input v-model.number="minRate" data-rate="min" type="number" step="any" min="0" class="input mt-1" placeholder="0" /></label>
            <label class="input-label mb-0">{{ t('keys.route.max') }}<input v-model.number="maxRate" data-rate="max" type="number" step="any" min="0" class="input mt-1" :placeholder="t('keys.route.any')" /></label>
          </div>
          <div>
            <label class="input-label" for="route-fallback">{{ t('keys.route.fallback') }}</label>
            <Select id="route-fallback" v-model="fallback" clearable :searchable="true" :options="fallbackOptions" :aria-label="t('keys.route.fallback')" :placeholder="t('keys.route.none')" />
          </div>
          <p class="text-xs leading-5 text-gray-500 dark:text-gray-400 sm:col-span-2">{{ t('keys.route.limits') }}</p>
        </div>
      </details>
      <div class="rounded-xl bg-indigo-50/70 px-3 py-2.5 text-xs dark:bg-indigo-500/10" aria-live="polite">
        <div class="flex items-center justify-between font-medium text-indigo-700 dark:text-indigo-300">
          {{ t('keys.route.preview', { count: picks.length }) }}
          <button type="button" :aria-label="t('common.refresh')" :disabled="pending" class="p-1" @click="revision++"><Icon name="refresh" size="sm" /></button>
        </div>
        <p v-if="validationError" class="text-red-600 dark:text-red-400">{{ validationError }}</p>
        <p v-else-if="pending">{{ t('common.loading') }}</p>
        <p v-else-if="failed">{{ t('keys.route.failed') }}</p>
        <p v-else-if="!picks.length" class="text-gray-600 dark:text-gray-300">{{ t('keys.route.empty') }}</p>
        <p v-else-if="directoryOnly" class="mb-2 leading-5 text-amber-700 dark:text-amber-300">{{ t('keys.route.directoryOnly') }}</p>
        <ol v-if="!validationError && !pending && !failed" class="space-y-1 text-gray-700 dark:text-gray-200">
          <li v-for="(id, index) in expanded ? picks : picks.slice(0, 3)" :key="id" class="flex gap-2"><span>{{ index + 1 }}.</span><span class="min-w-0 break-words">{{ label(id) }}</span><span v-if="id === fallback">{{ t('keys.route.fallback') }}</span></li>
        </ol>
        <button v-if="picks.length > 3 && !validationError && !pending && !failed" type="button"
          data-test="toggle-recommendations" :aria-expanded="expanded" @click="expanded = !expanded"
          class="mt-2 inline-flex items-center gap-1 font-medium text-indigo-700 dark:text-indigo-300">
          {{ expanded ? t('common.collapse') : t('keys.route.expandAll') }}
          <Icon name="chevronDown" size="xs" :class="{ 'rotate-180': expanded }" />
        </button>
      </div>
    </div>
    <div v-else class="space-y-3" role="tabpanel">
      <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('keys.route.manualHint') }}</p>
      <Select data-test="add-route" :model-value="null" :options="addOptions" :searchable="true" :aria-label="t('keys.route.add')" :placeholder="t('keys.route.add')" @update:model-value="addGroup">
        <template #option="{ option }">
          <GroupOptionItem v-if="option.group" :name="option.group.name" :platform="option.group.platform"
            :description="option.group.description" :subscription-type="option.group.subscription_type"
            :rate-multiplier="option.group.rate_multiplier" :user-rate-multiplier="rates[option.value]"
            :peak-rate-enabled="option.group.peak_rate_enabled" :peak-start="option.group.peak_start"
            :peak-end="option.group.peak_end" :peak-rate-multiplier="option.group.peak_rate_multiplier" />
        </template>
      </Select>
      <p v-if="validationError" role="alert" class="text-xs text-red-600 dark:text-red-400">{{ validationError }}</p>
      <VueDraggable v-model="ordered" handle=".route-handle" class="space-y-2" :force-fallback="true" :fallback-on-body="true"
        ghost-class="key-route-placeholder" fallback-class="key-route-drag" :fallback-tolerance="3">
        <div v-for="(id, index) in ordered" :key="id" :data-route-id="id" class="flex items-center gap-2 rounded-xl border border-gray-200 bg-white p-2 text-sm dark:border-dark-600 dark:bg-dark-800">
          <button type="button" class="route-handle cursor-grab touch-none p-1 text-gray-400 hover:text-indigo-500" :aria-label="t('keys.route.move', { name: label(id) })" @keydown.up.prevent.stop="move(index, -1)" @keydown.down.prevent.stop="move(index, 1)"><Icon name="dragHandle" :stroke-width="3" /></button>
          <span class="text-xs font-medium tabular-nums text-indigo-600 dark:text-indigo-300">{{ index + 1 }}</span>
          <PlatformIcon v-if="byId.get(id)" :platform="byId.get(id)!.platform" size="sm" />
          <span class="min-w-0 flex-1 break-words" :title="byId.get(id)?.description || ''">{{ label(id) }}</span>
          <button type="button" class="rounded-lg p-1.5 text-red-500 hover:bg-red-50 hover:text-red-700 dark:text-red-400 dark:hover:bg-red-900/20" :aria-label="t('keys.route.remove', { name: label(id) })" @click="ordered.splice(index, 1)"><Icon name="x" size="sm" /></button>
        </div>
      </VueDraggable>
    </div>
    <aside data-tour="route-cross-model" class="flex items-start gap-2 border-t border-gray-100 pt-3 text-xs leading-5 text-gray-500 dark:border-dark-600 dark:text-gray-400">
      <Icon name="infoCircle" size="sm" class="mt-0.5 shrink-0" aria-hidden="true" />
      <div id="route-cross-model-info" class="min-w-0 flex-1 space-y-1">
        <p><span class="font-medium text-gray-600 dark:text-gray-300">{{ t('keys.route.crossModelFallback') }} · </span>{{ t(crossModel ? (mode === 'manual' ? 'keys.route.manualCrossModelHint' : 'keys.route.crossModelHint') : 'keys.route.legacyHint') }}</p>
        <details v-if="crossModel">
          <summary class="cursor-pointer hover:text-indigo-600 dark:hover:text-indigo-300">{{ t('keys.route.crossModelDetails') }}</summary>
          <p class="mt-1 text-amber-700 dark:text-amber-300">{{ t('keys.route.crossModelLimits') }}</p>
        </details>
        <button v-else type="button" class="btn btn-primary text-xs" data-test="upgrade-routing" @click="crossModel = true">{{ t('keys.route.upgrade') }}</button>
      </div>
    </aside>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { VueDraggable } from 'vue-draggable-plus'
import { keysAPI } from '@/api'
import Icon from '@/components/icons/Icon.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import GroupOptionItem from '@/components/common/GroupOptionItem.vue'
import Select, { type SelectOption } from '@/components/common/Select.vue'
import { platformBadgeLightClass, platformLabel } from '@/utils/platformColors'
import { listKeyGroupProviders, expandKeyGroupProviders, compareKeyModels } from '@/utils/keyGroupProviders'
import type { ApiKey, Group, KeyRouting } from '@/types'
import { routingPreferences } from './routingPreferences'

const props = defineProps<{ initial: ApiKey | null; groups: Group[]; rates: Record<number, number> }>()
const { t } = useI18n()
const modes = ['smart', 'manual'] as const
const saved = props.initial?.routing
const smart = saved?.mode === 'smart' ? saved : null
const mode = ref<KeyRouting['mode']>(saved?.mode ?? (props.initial ? 'manual' : 'smart'))
const crossModel = ref(!props.initial || !!saved?.cross_model_fallback)
const modelLabel = computed(() => t(crossModel.value ? 'keys.route.modelAllowlist' : 'keys.route.models'))
const ordered = ref(saved?.mode === 'manual' ? [...saved.group_ids] : props.initial?.group_id ? [props.initial.group_id] : [])
const preference = ref(smart?.preference ?? 'balanced')
const required = ref([...(smart?.required_models ?? [])])
const excluded = ref([...(smart?.excluded_group_ids ?? [])])
const minRate = ref<number | ''>(smart?.min_rate ?? 0)
const maxRate = ref<number | ''>(smart?.max_rate ?? '')
const fallback = ref<number | null>(smart?.fallback_group_id ?? null)
const byId = computed(() => new Map(props.groups.map(g => [g.id, g])))
function label(id: number) {
  const g = byId.value.get(id)
  return g ? `${g.name} · ${props.rates[id] ?? g.rate_multiplier}×` : t('keys.route.unavailable')
}
const selectedProviders = ref(expandKeyGroupProviders(smart?.providers ?? []))
const providers = computed(() => listKeyGroupProviders().map(value => ({
  value, label: platformLabel(value),
  count: props.groups.filter(g => g.platform === value).length
})))
// 候选只来自当前用户可绑定的分组，不能从旧密钥反向补回已撤销权限的组。
const visibleGroups = computed(() => props.groups.filter(group => !selectedProviders.value.length ||
  selectedProviders.value.includes(group.platform)))
const options = computed(() => visibleGroups.value.map(group => ({ value: group.id, label: label(group.id), group })))
const fallbackOptions = computed(() => options.value.filter(g => !excluded.value.includes(g.value)))
const addOptions = computed(() => options.value.filter(o => !ordered.value.includes(o.value)))
function addGroup(id: number) {
  if (addOptions.value.some(g => g.value === id)) ordered.value.push(id)
}
function move(index: number, delta: number) {
  if (index + delta < 0 || index + delta >= ordered.value.length) return
  ordered.value.splice(index + delta, 0, ...ordered.value.splice(index, 1))
}
watch(excluded, ids => { if (fallback.value && ids.includes(fallback.value)) fallback.value = null })
const filterCount = computed(() => required.value.length + excluded.value.length + Number(!!minRate.value) + Number(maxRate.value !== '') + Number(!!fallback.value))
const filtersOpen = ref(filterCount.value > 0)
const routing = computed<KeyRouting>(() => mode.value === 'manual' ? {
  mode: 'manual', group_ids: [...ordered.value], cross_model_fallback: crossModel.value
} : {
  mode: 'smart', preference: preference.value, cross_model_fallback: crossModel.value,
  providers: selectedProviders.value.length ? [...selectedProviders.value] : undefined,
  required_models: [...required.value], excluded_group_ids: [...excluded.value],
  min_rate: minRate.value === '' ? 0 : minRate.value, max_rate: maxRate.value === '' ? undefined : maxRate.value,
  fallback_group_id: fallback.value ?? undefined
})
const models = ref<string[]>([])
// 仅编辑名称或额度时不迁移旧密钥，也不因临时缺少候选分组阻止用户停用密钥。
const initialRouting = JSON.stringify(routing.value)
const changed = computed(() => !props.initial || JSON.stringify(routing.value) !== initialRouting)
const modelsByGroup = ref<Record<number, string[]> | undefined>()
const modelOptions = computed<SelectOption[]>(() => {
  if (!modelsByGroup.value) return selectedProviders.value.length ? [] : models.value.map(value => ({ value, label: value }))
  const buckets = new Map<string, Set<string>>()
  for (const group of visibleGroups.value) {
    const names = modelsByGroup.value[group.id]
    if (!names?.length) continue
    const bucket = buckets.get(group.platform) ?? new Set<string>()
    for (const name of names) bucket.add(name)
    buckets.set(group.platform, bucket)
  }
  const result: SelectOption[] = []
  let header = 0
  for (const [platform, names] of buckets) {
    result.push({ value: --header, label: platformLabel(platform), platform, kind: 'group', disabled: true })
    for (const value of [...names].sort(compareKeyModels)) {
      result.push({ value, label: value, optionKey: `${platform}:${value}` })
    }
  }
  return result
})
watch(selectedProviders, () => {
  // 手动列表是明确选好的调用顺序，切换平台仅筛选待添加项。
  const ids = new Set(visibleGroups.value.map(g => g.id))
  excluded.value = excluded.value.filter(id => ids.has(id))
  if (fallback.value && !ids.has(fallback.value)) fallback.value = null
  if (modelsByGroup.value && required.value.length) {
    const names = new Set(modelOptions.value.map(o => o.value))
    required.value = required.value.filter(name => names.has(name))
  } else if (!modelsByGroup.value) {
    required.value = []
  }
})
const directoryOnly = ref(false)
const expanded = ref(false)
const recommended = ref<number[]>([])
const picks = computed(() => {
  const ids = new Set(visibleGroups.value.map(g => g.id))
  return recommended.value.filter(id => ids.has(id) && !excluded.value.includes(id))
})
const pending = ref(false)
const failed = ref(false)
const revision = ref(0)
const badRange = computed(() => minRate.value !== '' && maxRate.value !== '' && minRate.value > maxRate.value)
const validationError = computed(() => {
  if (!changed.value) return ''
  if (mode.value === 'manual') return ordered.value.length ? '' : t('keys.groupRequired')
  if (badRange.value) return t('keys.route.rangeError')
  if (!pending.value && !failed.value && !picks.value.length) return t('keys.route.empty')
  return ''
})
watch([routing, revision], ([policy], _, cleanup) => {
  expanded.value = false
  pending.value = false
  recommended.value = []
  if (policy.mode !== 'smart' || badRange.value) return
  const controller = new AbortController()
  pending.value = true
  failed.value = false
  const timer = setTimeout(async () => {
    try {
      const result = await keysAPI.previewRouting(policy, controller.signal)
      if (controller.signal.aborted) return
      recommended.value = result.group_ids
      modelsByGroup.value = result.models_by_group
      models.value = result.models
      directoryOnly.value = !!result.directory_only
    } catch {
      if (!controller.signal.aborted) failed.value = true
    } finally {
      if (!controller.signal.aborted) pending.value = false
    }
  }, 200)
  cleanup(() => { clearTimeout(timer); controller.abort() })
}, { immediate: true })

defineExpose({ routing, validationError, changed })
</script>

<style scoped>
.key-route-placeholder {
  @apply border-dashed border-indigo-300 bg-indigo-50 dark:border-indigo-500 dark:bg-indigo-950;
}
.key-route-placeholder > * {
  visibility: hidden;
}
.key-route-drag {
  /* 覆盖拖拽库的内联半透明样式，避免透出下层文字。 */
  opacity: 1 !important;
  @apply cursor-grabbing border-indigo-400 shadow-xl;
}
</style>
