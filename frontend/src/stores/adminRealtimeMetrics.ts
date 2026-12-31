import { defineStore } from 'pinia'
import { ref } from 'vue'

import { adminAPI } from '@/api/admin'
import type { DashboardRealtimeMetrics } from '@/api/admin/dashboard'

export const useAdminRealtimeMetricsStore = defineStore('adminRealtimeMetrics', () => {
  const metrics = ref<DashboardRealtimeMetrics | null>(null)
  const loading = ref(false)
  let activeRequest: Promise<void> | null = null

  // 头部和仪表盘共享同一请求，避免路由切换或连续点击产生重复查询。
  function refresh(): Promise<void> {
    if (activeRequest) return activeRequest

    loading.value = true
    activeRequest = adminAPI.dashboard.getRealtimeMetrics()
      .then(result => {
        metrics.value = result
      })
      .catch(error => {
        metrics.value = null
        console.error('读取当前并发失败:', error)
      })
      .finally(() => {
        loading.value = false
        activeRequest = null
      })

    return activeRequest
  }

  return {
    metrics,
    loading,
    refresh
  }
})
