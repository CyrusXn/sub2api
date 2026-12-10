<template>
  <BaseDialog :show="true" :title="t('support.aiConfig.title')" width="wide" :close-on-escape="!saving" :show-close-button="!saving" @close="emit('close')">
    <form id="support-ai-config-form" class="space-y-6" @submit.prevent="save">
      <p class="text-sm text-slate-600 dark:text-dark-200">{{ t('support.aiConfig.description') }}</p>
      <p v-if="loading" role="status" class="text-sm text-slate-500 dark:text-dark-300">{{ t('support.loading') }}</p>
      <fieldset :disabled="!loaded || saving" class="min-w-0 space-y-5">
        <label class="block space-y-2">
          <span class="text-sm font-semibold text-slate-800 dark:text-dark-100">{{ t('support.aiConfig.baseUrl') }}</span>
          <input v-model.trim="form.base_url" class="input w-full" type="url" required autocomplete="url" placeholder="https://ai.xnkaixin.eu.cc/" />
          <span class="block text-xs text-slate-500 dark:text-dark-300">{{ t('support.aiConfig.baseUrlHint') }}</span>
        </label>

        <div class="grid gap-5 md:grid-cols-2">
          <div class="space-y-2">
            <label for="support-ai-model" class="block text-sm font-semibold text-slate-800 dark:text-dark-100">{{ t('support.aiConfig.model') }}</label>
            <Select
              id="support-ai-model"
              v-model="form.model"
              :options="modelOptions"
              :searchable="true"
              :creatable="true"
              :disabled="!loaded || saving"
              :creatable-prefix="t('support.aiConfig.customModelPrefix')"
              :placeholder="t('support.aiConfig.modelPlaceholder')"
              :aria-label="t('support.aiConfig.model')"
            />
          </div>
          <div class="space-y-2">
            <label for="support-ai-key" class="block text-sm font-semibold text-slate-800 dark:text-dark-100">{{ t('support.aiConfig.apiKey') }}</label>
            <input id="support-ai-key" v-model="apiKey" class="input w-full" type="password" autocomplete="new-password" maxlength="4096" :disabled="clearApiKey" :placeholder="keyPlaceholder" />
            <span class="block text-xs text-slate-500 dark:text-dark-300">{{ t('support.aiConfig.apiKeyHint') }}</span>
            <label v-if="configured" class="inline-flex items-center gap-2 text-sm text-slate-700 dark:text-dark-200">
              <input v-model="clearApiKey" type="checkbox" class="rounded border-slate-300 text-indigo-600 focus:ring-indigo-500 dark:border-dark-600" @change="clearKeyInput" />
              {{ t('support.aiConfig.clearApiKey') }}
            </label>
          </div>
        </div>

        <section class="rounded-2xl border border-indigo-200 bg-gradient-to-br from-indigo-50/80 via-white to-violet-50/80 p-4 dark:border-indigo-900 dark:from-indigo-950/35 dark:via-dark-900 dark:to-violet-950/30 sm:p-5" :aria-label="t('support.aiConfig.reasoning')">
          <div class="flex flex-wrap items-start justify-between gap-2">
            <div>
              <h3 class="font-semibold text-slate-900 dark:text-white">{{ t('support.aiConfig.reasoning') }}</h3>
              <p class="mt-1 text-xs text-slate-600 dark:text-dark-200">{{ t('support.aiConfig.reasoningHint') }}</p>
            </div>
            <span class="rounded-full bg-white px-3 py-1 text-sm font-semibold capitalize text-indigo-700 shadow-sm dark:bg-dark-800 dark:text-indigo-200">{{ effort }}</span>
          </div>
          <input
            v-model.number="effortIndex"
            type="range"
            min="0"
            max="5"
            step="1"
            class="mt-5 w-full accent-indigo-600"
            :aria-label="t('support.aiConfig.reasoning')"
            :aria-valuetext="effort"
          />
          <div class="mt-2 grid grid-cols-6 text-center text-[11px] font-medium text-slate-500 dark:text-dark-300">
            <span v-for="level in effortLevels" :key="level" class="capitalize">{{ level }}</span>
          </div>
        </section>
      </fieldset>

      <p v-if="error" role="alert" class="text-sm text-red-700 dark:text-red-300">{{ error }}</p>
      <div class="flex flex-wrap justify-end gap-2 border-t border-slate-200 pt-4 dark:border-dark-700">
        <button type="button" class="btn btn-secondary" :disabled="saving" @click="emit('close')">{{ t('common.cancel') }}</button>
        <button type="submit" class="btn btn-primary" :disabled="!loaded || saving || !form.model.trim()">
          {{ t(saving ? 'support.aiConfig.saving' : 'support.aiConfig.save') }}
        </button>
      </div>
    </form>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Select from '@/components/common/Select.vue'
import { adminSupport, type SupportAIConfig, type SupportReasoningEffort } from '@/api/support'

const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const effortLevels = ['none', 'low', 'medium', 'high', 'xhigh', 'max'] as const
const modelOptions = [{ value: 'gpt-6.1-terra', label: 'gpt-6.1-terra' }]
const loading = ref(true)
const loaded = ref(false)
const saving = ref(false)
const configured = ref(false)
const clearApiKey = ref(false)
const apiKey = ref('')
const error = ref('')
const form = reactive({ base_url: 'https://ai.xnkaixin.eu.cc/', model: 'gpt-6.1-terra', reasoning_effort: 'medium' as SupportReasoningEffort })
const effortIndex = computed({
  get: () => Math.max(0, effortLevels.indexOf(form.reasoning_effort as typeof effortLevels[number])),
  set: (value: number) => { form.reasoning_effort = effortLevels[value] ?? 'medium' },
})
const effort = computed(() => effortLevels[effortIndex.value])
const keyPlaceholder = computed(() => configured.value ? t('support.aiConfig.keyConfigured') : t('support.aiConfig.keyMissing'))

function applyConfig(config: SupportAIConfig) {
  form.base_url = config.base_url || 'https://ai.xnkaixin.eu.cc/'
  form.model = config.model || 'gpt-6.1-terra'
  form.reasoning_effort = config.reasoning_effort
  configured.value = config.api_key_configured
}

function clearKeyInput() {
  if (clearApiKey.value) apiKey.value = ''
}

async function save() {
  if (saving.value || !loaded.value || !form.model.trim()) return
  saving.value = true
  error.value = ''
  try {
    const saved = await adminSupport.saveAIConfig({
      base_url: form.base_url,
      model: form.model.trim(),
      reasoning_effort: form.reasoning_effort,
      ...(!clearApiKey.value && apiKey.value.trim() ? { api_key: apiKey.value.trim() } : {}),
      ...(clearApiKey.value ? { clear_api_key: true } : {}),
    })
    applyConfig(saved)
    emit('close')
  } catch (err) {
    const failure = err as { status?: number; message?: string } | null
    error.value = failure?.status === 400 && failure.message ? failure.message : t('support.aiConfig.saveFailed')
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try {
    applyConfig(await adminSupport.aiConfig())
    loaded.value = true
  } catch {
    error.value = t('support.aiConfig.loadFailed')
  } finally {
    loading.value = false
  }
})
</script>
