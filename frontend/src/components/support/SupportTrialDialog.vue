<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { visitorSupport, type TrialEligibility } from '@/api/support'
import { contactIsValid, type ContactType } from './interactions'

const emit = defineEmits<{ close: []; ineligible: [Exclude<TrialEligibility, 'eligible'>] }>()
const { t } = useI18n()
const contactType = ref<ContactType>('qq')
const contact = ref('')
const busy = ref(false)
const submitted = ref(false)
const rejected = ref<'trialAlreadyApplied' | 'trialRecharged'>()
const error = ref('')
watch(contactType, () => { contact.value = ''; error.value = '' })
async function submit() {
  if (busy.value || submitted.value || rejected.value) return
  if (!contactIsValid(contactType.value, contact.value)) {
    error.value = contactType.value === 'qq' ? 'invalidQQ' : 'invalidWeChat'
    return
  }
  busy.value = true
  error.value = ''
  try {
    await visitorSupport.submitTrial(contactType.value, contact.value.trim())
    submitted.value = true
    contact.value = ''
    emit('ineligible', 'already_applied')
  } catch (err) {
    const failure = err as { status?: number; reason?: string }
    if (failure?.reason === 'SUPPORT_TRIAL_ALREADY_APPLIED' || failure?.reason === 'SUPPORT_TRIAL_RECHARGED') {
      const duplicate = failure.reason === 'SUPPORT_TRIAL_ALREADY_APPLIED'
      rejected.value = duplicate ? 'trialAlreadyApplied' : 'trialRecharged'
      contact.value = ''
      emit('ineligible', duplicate ? 'already_applied' : 'recharged')
    } else error.value = failure?.status === 429 ? 'rateLimited' : 'unavailable'
  } finally { busy.value = false }
}
</script>

<template>
  <BaseDialog :show="true" width="narrow" :title="t('support.claimTrial')" @close="!busy && emit('close')">
    <div class="space-y-3 rounded-xl border border-amber-300 bg-amber-50 p-4 text-amber-950 dark:border-amber-600/60 dark:bg-amber-950/40 dark:text-amber-100">
      <p v-if="submitted" role="status" class="text-sm font-semibold">{{ t('support.trialSubmitted') }}</p>
      <p v-else-if="rejected" role="status" class="text-sm font-semibold">{{ t(`support.${rejected}`) }}</p>
      <form v-else class="space-y-3" @submit.prevent="submit">
        <p id="support-contact-note" class="text-sm leading-6">{{ t('support.contactNote') }}</p>
        <fieldset class="flex flex-wrap gap-2" :disabled="busy">
          <legend class="mb-2 text-sm font-bold">{{ t('support.contactLabel') }}</legend>
          <label v-for="type in (['qq', 'wechat'] as const)" :key="type" class="inline-flex cursor-pointer items-center gap-2 rounded-lg border border-amber-400 px-3 py-1.5 text-sm font-semibold" :class="contactType === type ? 'bg-amber-200 text-amber-950' : ''">
            <input v-model="contactType" type="radio" name="support-contact-type" :value="type" class="accent-amber-700" />
            {{ t(type === 'qq' ? 'support.qq' : 'support.wechat') }}
          </label>
        </fieldset>
        <input id="support-contact" v-model="contact" :aria-label="t('support.contactLabel')" aria-describedby="support-contact-note" :aria-invalid="!!error || undefined" class="input focus:border-indigo-500 focus:ring-indigo-500/30" maxlength="64" :inputmode="contactType === 'qq' ? 'numeric' : 'text'" autocomplete="off" :placeholder="contactType === 'qq' ? '123456' : 'qwert_1'" :readonly="busy" required @input="error = ''" />
        <p v-if="error" role="alert" class="text-sm font-medium text-red-800 dark:text-red-300">{{ t(`support.errors.${error}`) }}</p>
        <button type="submit" class="rounded-lg bg-amber-500 px-3 py-2 text-sm font-bold text-slate-950 hover:bg-amber-400 disabled:opacity-60" :disabled="busy || !contact.trim()">{{ t(busy ? 'support.sending' : 'support.submitTrial') }}</button>
      </form>
    </div>
  </BaseDialog>
</template>
