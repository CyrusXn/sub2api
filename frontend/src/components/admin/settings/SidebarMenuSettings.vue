<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import SidebarMenuRows from './SidebarMenuRows.vue'
import { defaultPersonalVisibility, makeSidebarMenuDraft, type SidebarMenuDraft, type SidebarMenuPreference, type SidebarMenuScope, type SidebarMenuSettings, type SidebarVisibilityRules } from '@/utils/sidebarMenu'

const props = defineProps<{ settings: SidebarMenuSettings }>()
const { t } = useI18n()
const keys = 'admin.settings.sidebarMenus'
const scope = ref<SidebarMenuScope>()
const draft = ref<SidebarMenuDraft[]>([])
const notice = ref('')
const error = ref(false)
const resetting = ref(false)
const saving = ref(false)
const title = computed(() => scope.value ? `${t(`${keys}.title`)} · ${t(`${keys}.${scope.value}`)}` : '')

function open(section: SidebarMenuScope) {
  notice.value = ''
  draft.value = makeSidebarMenuDraft(props.settings.catalog[section], props.settings.preferences[section], props.settings.visibility[section])
  resetting.value = false
  error.value = false
  scope.value = section
}

function resetDraft() {
  if (!scope.value) return
  draft.value = makeSidebarMenuDraft(props.settings.catalog[scope.value], [], scope.value === 'personal' ? defaultPersonalVisibility : {})
  resetting.value = true
}

function flatten(rows: SidebarMenuDraft[]): SidebarMenuDraft[] {
  return rows.flatMap(row => [row, ...flatten(row.children ?? [])])
}

async function save() {
  const section = scope.value
  if (!section || saving.value) return
  const rows = flatten(draft.value)
  const entries: SidebarMenuPreference[] = rows.map(({ key, label }) => ({ key, label }))
  const visible = new Set(entries.map(entry => entry.key))
  const defaults = section === 'personal' ? defaultPersonalVisibility : {}
  const rules: SidebarVisibilityRules = { ...(resetting.value ? defaults : props.settings.visibility[section]) }
  for (const { key, visibility } of rows) {
    if (visibility === 'show' && !defaults[key]) delete rules[key]
    else rules[key] = visibility
  }
  // 编辑当前可见项时，保留暂时被功能开关或简易模式隐藏的菜单偏好。
  if (!resetting.value) entries.push(...props.settings.preferences[section].filter(entry => !visible.has(entry.key)))
  const admin = props.settings.adminId
  saving.value = true
  error.value = false
  try {
    if (!await props.settings.save(section, entries, rules)) {
      error.value = true
      return
    }
    if (admin !== props.settings.adminId) return
    scope.value = undefined
    notice.value = t(`${keys}.saved`)
  } finally {
    saving.value = false
  }
}

watch(() => props.settings.adminId, () => { scope.value = undefined; notice.value = '' }, { flush: 'sync' })
</script>

<template>
  <section v-if="settings.adminId" class="card p-6" aria-labelledby="sidebar-menu-settings-title">
    <h2 id="sidebar-menu-settings-title" class="text-lg font-semibold text-gray-900 dark:text-white">{{ t(`${keys}.title`) }}</h2>
    <p class="mt-1 text-sm text-gray-500 dark:text-dark-300">{{ t(`${keys}.description`) }}</p>
    <div class="mt-4 flex flex-wrap items-center gap-2">
      <button type="button" class="btn btn-secondary" :disabled="!settings.catalog.admin.length" @click="open('admin')">{{ t(`${keys}.admin`) }}</button>
      <button type="button" class="btn btn-secondary" :disabled="!settings.catalog.personal.length" @click="open('personal')">{{ t(`${keys}.personal`) }}</button>
      <p v-if="notice" role="status" class="text-sm text-indigo-700 dark:text-indigo-300">{{ notice }}</p>
    </div>
    <BaseDialog :show="!!scope" :title="title" width="wide" @close="!saving && (scope = undefined)">
      <p class="mb-3 text-sm text-gray-500 dark:text-dark-300">{{ t(`${keys}.instructions`) }}</p>
      <SidebarMenuRows v-if="scope" v-model="draft" :scope="scope" :disabled="saving" />
      <p v-if="error" role="alert" class="mt-3 text-sm text-red-700 dark:text-red-300">{{ t(`${keys}.saveFailed`) }}</p>
      <template #footer>
        <div class="flex flex-wrap justify-between gap-2">
          <button type="button" class="btn btn-secondary" :disabled="saving" @click="resetDraft">{{ t(`${keys}.reset`) }}</button>
          <div class="flex gap-2">
            <button type="button" class="btn btn-secondary" :disabled="saving" @click="scope = undefined">{{ t('common.cancel') }}</button>
            <button type="button" class="btn btn-primary" :disabled="saving" @click="save">{{ t(`${keys}.save`) }}</button>
          </div>
        </div>
      </template>
    </BaseDialog>
  </section>
</template>
