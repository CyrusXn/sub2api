<template>
  <div class="app-shell min-h-screen">
    <!-- Background Decoration -->
    <div class="app-atmosphere pointer-events-none fixed inset-0"></div>

    <AdminQuickActions v-if="isAdmin" />
    <UpstreamBalanceReminder v-if="isAdmin" />

    <!-- Sidebar -->
    <AppSidebar ref="sidebar" :menu-preferences="menuPreferences" />

    <!-- Main Content Area -->
    <div
      class="app-content-layer relative min-h-screen transition-all duration-300"
      :class="[sidebarCollapsed ? 'lg:ml-[72px]' : 'lg:ml-64', viewportFit && 'app-content-fit']"
    >
      <!-- Header -->
      <AppHeader :menu-title="menuTitle" @refresh-admin-metrics="emit('refresh-admin-metrics')" />

      <!-- Main Content -->
      <main class="p-4 md:p-6 lg:p-8">
        <slot :sidebar-menus="sidebarMenus" />
      </main>
    </div>
  </div>
</template>

<script setup lang="ts">
import '@/styles/onboarding.css'
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useAppStore } from '@/stores'
import { useAdminSettingsStore } from '@/stores/adminSettings'
import { updateSidebarVisibility } from '@/api/admin/settings'
import { useAuthStore } from '@/stores/auth'
import { useOnboardingTour } from '@/composables/useOnboardingTour'
import { useOnboardingStore } from '@/stores/onboarding'
import AppSidebar from './AppSidebar.vue'
import AppHeader from './AppHeader.vue'
import AdminQuickActions from './AdminQuickActions.vue'
import UpstreamBalanceReminder from '@/components/admin/balance/UpstreamBalanceReminder.vue'
import { readSidebarMenus, resolvePersonalVisibility, saveSidebarMenu, sidebarTitleOverride, type SidebarMenuCatalog, type SidebarMenuPreference, type SidebarMenuScope, type SidebarVisibilityRules } from '@/utils/sidebarMenu'

defineProps<{ viewportFit?: boolean }>()

const appStore = useAppStore()
const authStore = useAuthStore()
const adminSettingsStore = useAdminSettingsStore()
const sidebarCollapsed = computed(() => appStore.sidebarCollapsed)
const isAdmin = computed(() => authStore.user?.role === 'admin')
const route = useRoute()
const sidebar = ref<InstanceType<typeof AppSidebar> | null>(null)
const adminId = computed(() => isAdmin.value ? authStore.user?.id : undefined)
const menuPreferences = ref(readSidebarMenus())
watch(adminId, id => { menuPreferences.value = readSidebarMenus(id) }, { immediate: true, flush: 'sync' })
const catalog = computed<SidebarMenuCatalog>(() => sidebar.value?.menuCatalog ?? { admin: [], personal: [] })
const menuTitle = computed(() => adminId.value && (
  sidebarTitleOverride(route.path, catalog.value.admin, menuPreferences.value.admin)
  ?? sidebarTitleOverride(route.path, catalog.value.personal, menuPreferences.value.personal)
) || undefined)

const visibility = computed(() => ({ admin: adminSettingsStore.sidebarVisibility, personal: resolvePersonalVisibility(appStore.cachedPublicSettings?.sidebar_personal_visibility) }))

async function saveMenu(scope: SidebarMenuScope, preferences: SidebarMenuPreference[], rules: SidebarVisibilityRules) {
  const id = adminId.value
  if (!id) return false
  const previous = visibility.value[scope]
  const changed = Object.keys(previous).length !== Object.keys(rules).length || Object.entries(rules).some(([key, mode]) => previous[key] !== mode)
  if (changed) {
    try { await updateSidebarVisibility(scope, rules) } catch { return false }
    if (scope === 'admin') adminSettingsStore.sidebarVisibility = rules
    else if (appStore.cachedPublicSettings) appStore.cachedPublicSettings.sidebar_personal_visibility = rules
  }
  if (adminId.value !== id || !saveSidebarMenu(id, scope, preferences)) return false
  menuPreferences.value = readSidebarMenus(id)
  return true
}
const sidebarMenus = computed(() => ({ adminId: adminId.value, catalog: catalog.value, preferences: menuPreferences.value, visibility: visibility.value, save: saveMenu }))

const { replayTour } = useOnboardingTour({
  storageKey: isAdmin.value ? 'admin_guide' : 'user_guide',
  autoStart: true
})

const onboardingStore = useOnboardingStore()
const emit = defineEmits<{
  'refresh-admin-metrics': []
}>()

onMounted(() => {
  onboardingStore.setReplayCallback(replayTour)
})

defineExpose({ replayTour })
</script>

<style scoped>
/* 用实际页头高度分配空间，管理指标换行时也不用估算视口偏移。 */
@media (min-width: 768px) and (min-height: 560px) {
  .app-content-fit { @apply flex h-dvh min-h-0 flex-col; }
  .app-content-fit > main { @apply flex min-h-0 flex-1 flex-col !py-4; }
}
</style>
