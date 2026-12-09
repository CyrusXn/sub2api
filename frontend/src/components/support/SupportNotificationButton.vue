<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'

const { t } = useI18n()
const permission = ref(typeof Notification !== 'undefined' ? Notification.permission : 'unsupported')
async function enable() {
  try { permission.value = await Notification.requestPermission() } catch { permission.value = 'unsupported' }
}
</script>

<template>
  <button v-if="permission === 'default'" type="button" class="font-semibold text-teal-700 underline underline-offset-2 dark:text-teal-300" @click="enable">
    {{ t('support.enableNotifications') }}
  </button>
  <span v-else-if="permission === 'granted'" class="text-slate-500 dark:text-dark-300">{{ t('support.notificationsOn') }}</span>
  <span v-else class="text-slate-500 dark:text-dark-300">{{ t('support.notificationsUnavailable') }}</span>
</template>
