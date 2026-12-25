<template>
  <span
    class="inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2 py-0.5 text-xs font-medium"
    :class="theme ? [theme.text, theme.tint] : 'bg-slate-100 text-slate-700 dark:bg-slate-700 dark:text-slate-200'"
  >
    <Icon :name="theme?.icon ?? 'dragHandle'" size="sm" :stroke-width="theme ? 1.8 : 3" aria-hidden="true" />
    <span class="flex flex-col items-start">
      <span v-if="routing.mode === 'smart'">{{ t('keys.route.smart') }} · {{ t(`keys.route.${routing.preference}`) }}</span>
      <span v-else>{{ t('keys.route.ordered', { count: routing.group_ids.length }) }}</span>
      <span v-if="routing.cross_model_fallback" class="flex items-center gap-1 text-indigo-700 dark:text-indigo-300">
        <Icon name="sparkles" size="xs" :stroke-width="2" aria-hidden="true" />
        {{ t('keys.route.crossModelFallback') }}
      </span>
    </span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { KeyRouting } from '@/types'
import { routingPreferences } from './routingPreferences'

const props = defineProps<{ routing: KeyRouting }>()
const { t } = useI18n()
const theme = computed(() => props.routing.mode === 'smart' ? routingPreferences[props.routing.preference] : null)
</script>
