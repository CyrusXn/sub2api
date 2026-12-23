<template>
  <section data-tour="key-form-group" :data-valid="!validationError" class="space-y-4">
    <div role="tablist" :aria-label="t('keys.route.title')" class="flex rounded-xl bg-gray-100 p-1 dark:bg-dark-900">
      <button v-for="tab in modes" :key="tab" type="button" role="tab" :aria-selected="mode === tab"
        :data-tour="`route-${tab}`" class="flex flex-1 items-center justify-center gap-2 rounded-lg py-2 text-sm font-semibold"
        :class="mode === tab ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300' : 'text-gray-500 dark:text-gray-400'"
        @click="mode = tab">
        <Icon :name="tab === 'smart' ? 'sparkles' : 'dragHandle'" size="sm" />{{ t(`keys.route.${tab}`) }}
      </button>
    </div>
    <div v-if="mode === 'smart'" class="space-y-3" role="tabpanel">
      <div class="grid grid-cols-3 gap-2">
        <button v-for="option in preferences" :key="option.id" type="button" :aria-pressed="preference === option.id"
          :data-pref="option.id" class="flex flex-col items-center gap-2 rounded-xl border px-1 py-3 text-sm font-medium hover:border-primary-400"
          :class="preference === option.id ? 'border-primary-500 bg-primary-50 text-primary-700 ring-1 ring-primary-500 dark:bg-primary-500/10 dark:text-primary-300' : 'border-gray-200 text-gray-700 dark:border-dark-600 dark:text-gray-200'"
          @click="preference = option.id">
          <Icon :name="option.icon" class="text-primary-500" />{{ t(`keys.route.${option.id}`) }}
        </button>
      </div>
      <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t(`keys.route.${preference}Hint`) }} {{ t('keys.route.dynamic') }}</p>
      <details :open="filtersOpen" class="rounded-xl border border-gray-200 dark:border-dark-600" @toggle="filtersOpen = ($event.target as HTMLDetailsElement).open">
        <summary class="cursor-pointer px-3 py-2.5 text-sm font-medium text-primary-700 dark:text-primary-300">{{ t('keys.route.filters') }}<span v-if="filterCount"> · {{ filterCount }}</span></summary>
        <div class="space-y-3 px-3 pb-3">
          <div>
            <label class="input-label" for="route-models">{{ t('keys.route.models') }}</label>
            <Select id="route-models" v-model="required" multiple clearable :searchable="true" :options="modelOptions" :aria-label="t('keys.route.models')" :placeholder="t('keys.route.any')" />
          </div>
          <div>
            <label class="input-label" for="route-excluded">{{ t('keys.route.excluded') }}</label>
            <Select id="route-excluded" v-model="excluded" multiple clearable :searchable="true" :options="options" :aria-label="t('keys.route.excluded')" :placeholder="t('keys.route.none')" />
          </div>
          <div class="grid grid-cols-2 gap-3">
            <label class="input-label mb-0">{{ t('keys.route.min') }}<input v-model.number="minRate" data-rate="min" type="number" step="any" min="0" class="input mt-1" :placeholder="t('keys.route.any')" /></label>
            <label class="input-label mb-0">{{ t('keys.route.max') }}<input v-model.number="maxRate" data-rate="max" type="number" step="any" min="0" class="input mt-1" :placeholder="t('keys.route.any')" /></label>
          </div>
          <div>
            <label class="input-label" for="route-fallback">{{ t('keys.route.fallback') }}</label>
            <Select id="route-fallback" v-model="fallback" clearable :searchable="true" :options="fallbackOptions" :aria-label="t('keys.route.fallback')" :placeholder="t('keys.route.none')" />
          </div>
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('keys.route.limits') }}</p>
        </div>
      </details>
      <div class="rounded-xl bg-primary-50/70 px-3 py-2.5 text-xs dark:bg-primary-500/10" aria-live="polite">
        <div class="flex items-center justify-between font-medium text-primary-700 dark:text-primary-300">
          {{ t('keys.route.preview') }}
          <button type="button" :aria-label="t('common.refresh')" :disabled="pending" class="p-1" @click="revision++"><Icon name="refresh" size="sm" /></button>
        </div>
        <p v-if="validationError" class="text-red-600 dark:text-red-400">{{ validationError }}</p>
        <p v-else-if="pending">{{ t('common.loading') }}</p>
        <p v-else-if="failed">{{ t('keys.route.failed') }}</p>
        <ol v-else class="space-y-1 text-gray-700 dark:text-gray-200">
          <li v-for="(id, index) in recommended.slice(0, 3)" :key="id" class="flex gap-2"><span>{{ index + 1 }}.</span><span class="truncate">{{ label(id) }}</span><span v-if="id === fallback">{{ t('keys.route.fallback') }}</span></li>
        </ol>
      </div>
    </div>
    <div v-else class="space-y-3" role="tabpanel">
      <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('keys.route.manualHint') }}</p>
      <div v-if="!initial" class="flex flex-wrap gap-1.5" data-tour="key-form-provider">
        <label v-for="item in providers" :key="item.id">
          <input type="radio" name="key-provider" class="peer sr-only" :value="item.id" v-model="provider" :disabled="!item.count" />
          <span class="inline-flex cursor-pointer rounded-lg border border-gray-200 px-2 py-1.5 text-xs text-gray-600 peer-checked:border-primary-500 peer-checked:text-primary-600 peer-focus-visible:ring-2 peer-disabled:opacity-40 dark:border-dark-600 dark:text-gray-200 dark:peer-checked:text-primary-300">{{ t(`keys.providers.${item.id}`) }}</span>
        </label>
        <p v-if="!groups.length" class="text-xs">{{ t('common.noGroupsAvailable') }}</p>
      </div>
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
      <VueDraggable v-model="ordered" handle=".route-handle" class="space-y-2" :animation="0">
        <div v-for="(id, index) in ordered" :key="id" :data-route-id="id" class="flex items-center gap-2 rounded-xl border border-gray-200 p-2 text-sm dark:border-dark-600">
          <button type="button" class="route-handle cursor-grab touch-none p-1 text-gray-400 hover:text-primary-500" :aria-label="t('keys.route.move', { name: label(id) })" @keydown.up.prevent.stop="move(index, -1)" @keydown.down.prevent.stop="move(index, 1)"><Icon name="dragHandle" :stroke-width="3" /></button>
          <span class="text-xs font-medium tabular-nums text-primary-600 dark:text-primary-300">{{ index + 1 }}</span>
          <PlatformIcon v-if="byId.get(id)" :platform="byId.get(id)!.platform" size="sm" />
          <span class="min-w-0 flex-1 break-words" :title="byId.get(id)?.description || ''">{{ label(id) }}</span>
          <button type="button" class="rounded-lg p-1.5 text-gray-400 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20" :aria-label="t('keys.route.remove', { name: label(id) })" @click="ordered.splice(index, 1)"><Icon name="x" size="sm" /></button>
        </div>
      </VueDraggable>
    </div>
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
import Select from '@/components/common/Select.vue'
import { KEY_GROUP_PROVIDERS, getKeyGroupProvider, type KeyGroupProvider } from '@/utils/keyGroupProviders'
import type { ApiKey, Group, KeyRouting } from '@/types'

const props = defineProps<{ initial: ApiKey | null; groups: Group[]; rates: Record<number, number> }>()
const { t } = useI18n()
const modes = ['smart', 'manual'] as const
const preferences = [{ id: 'economy', icon: 'dollar' }, { id: 'balanced', icon: 'chartBar' }, { id: 'fast', icon: 'bolt' }] as const
const saved = props.initial?.routing
const smart = saved?.mode === 'smart' ? saved : null
const mode = ref<KeyRouting['mode']>(saved?.mode ?? (props.initial ? 'manual' : 'smart'))
const ordered = ref(saved?.mode === 'manual' ? [...saved.group_ids] : props.initial?.group_id ? [props.initial.group_id] : [])
const preference = ref(smart?.preference ?? 'balanced')
const required = ref([...(smart?.required_models ?? [])])
const excluded = ref([...(smart?.excluded_group_ids ?? [])])
const minRate = ref<number | ''>(smart?.min_rate ?? '')
const maxRate = ref<number | ''>(smart?.max_rate ?? '')
const fallback = ref<number | null>(smart?.fallback_group_id ?? null)
const byId = computed(() => new Map(props.groups.map(g => [g.id, g])))
function label(id: number) {
  const g = byId.value.get(id)
  return g ? `${g.name} · ${props.rates[id] ?? g.rate_multiplier}×` : `#${id} · ${t('keys.route.unavailable')}`
}
const options = computed(() => [...new Set([...byId.value.keys(), ...excluded.value, ...(fallback.value ? [fallback.value] : [])])].map(value => ({ value, label: label(value), group: byId.value.get(value) })))
const fallbackOptions = computed(() => options.value.filter(g => !excluded.value.includes(g.value)))
const provider = ref<KeyGroupProvider>('anthropic')
const providers = computed(() => KEY_GROUP_PROVIDERS.map(id => ({ id, count: props.groups.filter(g => getKeyGroupProvider(g.platform) === id).length })))
watch(providers, items => {
  if (!items.some(p => p.id === provider.value && p.count)) provider.value = items.find(p => p.count)?.id ?? 'anthropic'
}, { immediate: true })
const addOptions = computed(() => options.value.filter(o => {
  const group = byId.value.get(o.value)
  return group && !ordered.value.includes(o.value) && (props.initial || getKeyGroupProvider(group.platform) === provider.value)
}))
function addGroup(id: number) {
  if (addOptions.value.some(g => g.value === id)) ordered.value.push(id)
}
function move(index: number, delta: number) {
  if (index + delta < 0 || index + delta >= ordered.value.length) return
  ordered.value.splice(index + delta, 0, ...ordered.value.splice(index, 1))
}
watch(excluded, ids => { if (fallback.value && ids.includes(fallback.value)) fallback.value = null })
const filterCount = computed(() => required.value.length + excluded.value.length + Number(minRate.value !== '') + Number(maxRate.value !== '') + Number(!!fallback.value))
const filtersOpen = ref(filterCount.value > 0)
const routing = computed<KeyRouting>(() => mode.value === 'manual' ? { mode: 'manual', group_ids: [...ordered.value] } : {
  mode: 'smart', preference: preference.value, required_models: [...required.value], excluded_group_ids: [...excluded.value],
  min_rate: minRate.value === '' ? undefined : minRate.value, max_rate: maxRate.value === '' ? undefined : maxRate.value,
  fallback_group_id: fallback.value ?? undefined
})
const models = ref<string[]>([])
// 仅编辑名称或额度时不迁移旧密钥，也不因临时缺少候选分组阻止用户停用密钥。
const initialRouting = JSON.stringify(routing.value)
const changed = computed(() => !props.initial || JSON.stringify(routing.value) !== initialRouting)
const modelOptions = computed(() => [...new Set([...models.value, ...required.value])].map(value => ({ value, label: value })))
const recommended = ref<number[]>([])
const pending = ref(false)
const failed = ref(false)
const revision = ref(0)
const badRange = computed(() => minRate.value !== '' && maxRate.value !== '' && minRate.value > maxRate.value)
const validationError = computed(() => {
  if (!changed.value) return ''
  if (mode.value === 'manual') return ordered.value.length ? '' : t('keys.groupRequired')
  if (badRange.value) return t('keys.route.rangeError')
  if (!pending.value && !failed.value && !recommended.value.length) return t('keys.route.empty')
  return ''
})
watch([routing, revision], ([policy], _, cleanup) => {
  if (policy.mode !== 'smart' || badRange.value) return
  const controller = new AbortController()
  pending.value = true
  failed.value = false
  const timer = setTimeout(async () => {
    try {
      const result = await keysAPI.previewRouting(policy, controller.signal)
      if (controller.signal.aborted) return
      recommended.value = result.group_ids
      models.value = result.models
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
