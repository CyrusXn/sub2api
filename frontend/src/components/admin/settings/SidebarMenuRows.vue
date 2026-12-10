<script setup lang="ts">
import { computed } from 'vue'
import { VueDraggable } from 'vue-draggable-plus'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import Select from '@/components/common/Select.vue'
import type { SidebarMenuDraft, SidebarMenuScope } from '@/utils/sidebarMenu'

const props = defineProps<{ scope: SidebarMenuScope; disabled: boolean }>()
const rows = defineModel<SidebarMenuDraft[]>({ required: true })
const { t } = useI18n()
const keys = 'admin.settings.sidebarMenus'
const options = computed(() => [
  { value: 'show', label: t(`${keys}.visible`) },
  ...(props.scope === 'personal' ? [{ value: 'user', label: t(`${keys}.hideUser`) }] : []),
  { value: 'all', label: t(`${keys}.${props.scope === 'personal' ? 'hideBoth' : 'hideAdmin'}`) },
])

function move(index: number, delta: number) {
  const target = index + delta
  if (target < 0 || target >= rows.value.length) return
  const reordered = [...rows.value]
  const [row] = reordered.splice(index, 1)
  reordered.splice(target, 0, row)
  rows.value = reordered
}
</script>

<template>
  <VueDraggable v-model="rows" :disabled="disabled" :animation="150" handle=".sidebar-menu-drag-handle" class="space-y-2">
    <div v-for="(row, index) in rows" :key="row.key" class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
      <div class="flex flex-wrap items-center gap-2 p-2 sm:flex-nowrap">
        <span class="sidebar-menu-drag-handle cursor-grab px-1 text-gray-500 active:cursor-grabbing dark:text-dark-300" aria-hidden="true"><Icon name="dragHandle" size="md" /></span>
        <span class="min-w-0 flex-1 break-all text-sm font-medium text-gray-700 dark:text-dark-100">{{ row.defaultLabel }}</span>
        <input v-model="row.label" :disabled="disabled" :aria-label="t(`${keys}.rename`, { name: row.defaultLabel })" :placeholder="row.defaultLabel" maxlength="40" class="input order-last min-w-0 basis-full sm:order-none sm:basis-1/4" />
        <Select v-model="row.visibility" :options="options" :searchable="true" :disabled="disabled || row.key === '/admin/settings'" :aria-label="t(`${keys}.visibility`, { name: row.defaultLabel })" class="order-last min-w-0 basis-full sm:order-none sm:basis-1/4" />
        <button type="button" class="btn btn-secondary btn-sm !px-2" :disabled="disabled || index === 0" :aria-label="t(`${keys}.up`, { name: row.defaultLabel })" @click="move(index, -1)"><Icon name="chevronUp" size="sm" /></button>
        <button type="button" class="btn btn-secondary btn-sm !px-2" :disabled="disabled || index === rows.length - 1" :aria-label="t(`${keys}.down`, { name: row.defaultLabel })" @click="move(index, 1)"><Icon name="chevronDown" size="sm" /></button>
      </div>
      <SidebarMenuRows v-if="row.children?.length" v-model="row.children" :scope="scope" :disabled="disabled" class="mb-2 ml-6 mr-2 border-l border-indigo-200 pl-2 dark:border-indigo-800" />
    </div>
  </VueDraggable>
</template>
