<template>
  <aside
    data-testid="model-billing-notice"
    :aria-label="t('home.publicCatalog.billingNotice.title')"
    class="flex items-start gap-2.5 rounded-lg border border-teal-200 border-l-4 border-l-teal-600 bg-teal-50 px-3 py-3 text-sm text-teal-950 dark:border-teal-800 dark:border-l-teal-400 dark:bg-teal-950/50 dark:text-teal-50 sm:px-4"
  >
    <Icon name="infoCircle" size="sm" class="mt-0.5 shrink-0 text-teal-700 dark:text-teal-300" aria-hidden="true" />
    <div class="min-w-0 flex-1">
      <p class="font-bold leading-snug">{{ t('home.publicCatalog.billingNotice.title') }}</p>
      <p class="my-2 rounded-md bg-amber-100 px-3 py-2 text-base leading-snug text-amber-950 dark:bg-amber-300/15 dark:text-amber-100 sm:text-lg">
        <strong class="font-bold">{{ t('home.publicCatalog.billingNotice.cnyRule') }}</strong>
      </p>
      <p class="mb-2 flex items-start gap-2 rounded-md border border-teal-200 bg-white/80 px-3 py-2 text-base leading-snug text-teal-950 dark:border-teal-800 dark:bg-teal-900/50 dark:text-teal-50">
        <Icon name="checkCircle" size="sm" class="mt-0.5 shrink-0 text-teal-700 dark:text-teal-300" aria-hidden="true" />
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
