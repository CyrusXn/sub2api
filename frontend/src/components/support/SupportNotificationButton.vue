<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { requestSupportNotificationPermission } from './notifications'

const { t } = useI18n()
const currentPermission = () => typeof Notification !== 'undefined' ? Notification.permission : 'unsupported'
const permission = ref(currentPermission())
function refreshPermission() { permission.value = currentPermission() }
async function enable() {
  permission.value = await requestSupportNotificationPermission()
}
onMounted(() => window.addEventListener('focus', refreshPermission))
onUnmounted(() => window.removeEventListener('focus', refreshPermission))
</script>

<template>
  <button v-if="permission === 'default'" type="button" class="rounded-lg bg-amber-50 px-3 py-1.5 font-bold text-amber-800 ring-1 ring-amber-400 hover:bg-amber-100 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-amber-500 dark:bg-amber-950/70 dark:text-amber-300 dark:ring-amber-600 dark:hover:bg-amber-950" @click="enable">
    {{ t('support.enableNotifications') }}
  </button>
  <span v-else-if="permission === 'granted'" class="text-slate-500 dark:text-dark-300">{{ t('support.notificationsOn') }}</span>
  <span v-else class="text-slate-500 dark:text-dark-300">{{ t('support.notificationsUnavailable') }}</span>
</template>
