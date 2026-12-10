<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { adminSupport, type SupportQuickReply } from '@/api/support'
const props = defineProps<{ items: SupportQuickReply[] }>()
const emit = defineEmits<{ close: []; saved: [items: SupportQuickReply[]] }>()
const { t } = useI18n()
const rows = ref(props.items.map(item => ({ ...item })))
const saving = ref(false)
const failed = ref(false)
const valid = computed(() => rows.value.every(row => row.label.trim() && row.body.trim()))
async function save() {
  if (!valid.value || saving.value) return
  saving.value = true
  failed.value = false
  try { emit('saved', await adminSupport.saveQuickReplies(rows.value)) }
  catch { failed.value = true }
  finally { saving.value = false }
}
</script>
<template>
  <BaseDialog :show="true" :title="t('support.editQuickReplies')" width="wide" @close="!saving && $emit('close')">
    <form id="support-quick-reply-form" class="space-y-3" @submit.prevent="save">
      <p class="text-sm text-slate-600 dark:text-dark-200">{{ t('support.quickRepliesHint') }}</p>
      <fieldset :disabled="saving" class="space-y-3">
        <div v-for="(row, idx) in rows" :key="idx" class="space-y-2 rounded-xl border border-slate-200 p-3 dark:border-dark-700">
          <div class="flex items-center gap-2">
            <input v-model="row.label" class="input min-w-0" maxlength="24" :aria-label="t('support.quickReplyLabel')" :placeholder="t('support.quickReplyLabel')" required />
            <button type="button" class="btn btn-secondary shrink-0" @click="rows.splice(idx, 1)">{{ t('support.removeQuickReply') }}</button>
          </div>
          <textarea v-model="row.body" class="input" rows="2" maxlength="800" :aria-label="t('support.quickReplyBody')" :placeholder="t('support.quickReplyBody')" required />
        </div>
        <button type="button" class="btn btn-secondary" :disabled="rows.length >= 20" @click="rows.push({ label: '', body: '' })">{{ t('support.addQuickReply') }}</button>
      </fieldset>
      <p v-if="failed" role="alert" class="text-sm text-red-700 dark:text-red-300">{{ t('support.quickRepliesFailed') }}</p>
    </form>
    <template #footer>
      <button type="button" class="btn btn-secondary" :disabled="saving" @click="$emit('close')">{{ t('common.cancel') }}</button>
      <button type="submit" form="support-quick-reply-form" class="btn btn-primary" :disabled="saving || !valid">{{ t(saving ? 'support.aiConfig.saving' : 'support.aiConfig.save') }}</button>
    </template>
  </BaseDialog>
</template>
