<template>
  <aside
    data-testid="model-billing-notice"
    :aria-label="t('home.publicCatalog.billingNotice.title')"
    class="flex items-start gap-2.5 rounded-lg border border-indigo-200 border-l-4 border-l-indigo-600 bg-indigo-50 px-3 py-3 text-sm text-indigo-950 dark:border-indigo-800 dark:border-l-indigo-400 dark:bg-indigo-950/50 dark:text-indigo-50 sm:px-4"
  >
    <Icon name="infoCircle" size="sm" class="mt-0.5 shrink-0 text-indigo-700 dark:text-indigo-300" aria-hidden="true" />
    <div class="min-w-0 flex-1">
      <p class="font-bold leading-snug">{{ t('home.publicCatalog.billingNotice.title') }}</p>
      <p class="my-2 rounded-md bg-amber-100 px-3 py-2 text-base leading-snug text-amber-950 dark:bg-amber-300/15 dark:text-amber-100 sm:text-lg">
        <strong class="font-bold">{{ t('home.publicCatalog.billingNotice.cnyRule') }}</strong>
      </p>
      <p class="mb-2 flex items-start gap-2 rounded-md border border-indigo-200 bg-white/80 px-3 py-2 text-base leading-snug text-indigo-950 dark:border-indigo-800 dark:bg-indigo-900/50 dark:text-indigo-50">
        <Icon name="checkCircle" size="sm" class="mt-0.5 shrink-0 text-indigo-700 dark:text-indigo-300" aria-hidden="true" />
        <strong class="font-semibold">{{ t('home.publicCatalog.billingNotice.details') }}</strong>
      </p>
      <p class="leading-relaxed">{{ t('home.publicCatalog.billingNotice.comparison') }}</p>
    </div>
  </aside>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

const { t } = useI18n()
</script>
