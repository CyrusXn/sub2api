<template>
  <section class="rounded-xl border border-gray-200 bg-white p-4 dark:border-dark-700 dark:bg-dark-800">
    <button type="button" class="flex w-full items-center justify-between text-sm font-semibold" :aria-expanded="opened" @click="toggle">
      <span>上游现金余额</span><span>{{ opened ? '收起' : '管理余额' }}</span>
    </button>
    <div v-if="opened" class="mt-4 space-y-4">
      <p class="text-xs text-gray-500">上游显示金额按 1:1 记人民币。自动现金余额取 24 小时内有效探测的最小值；查不到时按 0 统计，恢复探测后自动更新。已停用站点按 0 记账。</p>
      <p v-if="loading" class="text-sm">正在读取资产…</p>
      <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
      <div class="overflow-x-auto">
        <table class="w-full text-sm">
          <thead><tr class="text-left text-gray-500"><th class="p-2">站点</th><th class="p-2">现金余额</th><th class="p-2">操作</th></tr></thead>
          <tbody><tr v-for="asset in assets" :key="asset.site_id" class="border-t border-gray-100 dark:border-dark-700">
            <td class="p-2">{{ asset.site_name }}<small class="block text-gray-500">{{ asset.domain }}</small></td>
            <td class="p-2">{{ money(asset.cash_balance) }}<small v-if="asset.manual_balance != null" class="block text-amber-600">手工余额（自动探测恢复后会自动更新）</small></td>
            <td class="p-2"><button class="btn btn-secondary" @click="edit(asset)">校正余额</button></td>
          </tr></tbody>
        </table>
      </div>
      <form v-if="draft" class="space-y-3 rounded-lg bg-gray-50 p-4 dark:bg-dark-900" @submit.prevent="save">
        <h3 class="font-medium">{{ draft.site_name }} · 资产配置</h3>
        <label class="text-sm">手工现金余额（留空使用自动探测）<input v-model="manualCash" class="input mt-1 w-full" type="number" min="0" step="0.01" /></label>
        <div class="flex gap-2"><button class="btn btn-primary" :disabled="busy">保存资产配置</button><button type="button" class="btn btn-secondary" :disabled="busy" @click="draft = null">取消</button></div>
      </form>
    </div>
  </section>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { balanceCenterAPI, type BalanceCenterAsset } from '@/api/admin/balanceCenter'
import { useAppStore } from '@/stores/app'

const app = useAppStore()
const opened = ref(false)
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const assets = ref<BalanceCenterAsset[]>([])
const draft = ref<BalanceCenterAsset | null>(null)
const manualCash = ref('')
function money(value: number | null) { return value == null ? '待核对' : `¥${value.toFixed(2)}` }
function message(e: unknown) { return (e as { response?: { data?: { message?: string } } })?.response?.data?.message || '操作失败，请稍后重试' }
async function load() {
  loading.value = true
  try { assets.value = await balanceCenterAPI.assets(); error.value = '' } catch (e) { error.value = message(e) } finally { loading.value = false }
}
async function toggle() { opened.value = !opened.value; if (opened.value) await load() }
function edit(a: BalanceCenterAsset) {
  draft.value = { ...a }
  manualCash.value = a.manual_balance == null ? '' : String(a.manual_balance)
}
async function save() {
  if (!draft.value) return
  busy.value = true
  try {
    await balanceCenterAPI.saveAsset({ ...draft.value, manual_balance: manualCash.value === '' ? null : Number(manualCash.value) })
    draft.value = null
    app.showSuccess('资产配置已保存，未新增充值记录')
    await load()
  } catch (e) { error.value = message(e) } finally { busy.value = false }
}
</script>
