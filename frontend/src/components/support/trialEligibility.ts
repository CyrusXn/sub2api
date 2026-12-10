import { computed, ref, watch, type InjectionKey } from 'vue'
import { visitorSupport, type TrialEligibility } from '@/api/support'

export function createTrialEligibility(userId: () => number | undefined) {
  const eligibility = ref<TrialEligibility>()
  let generation = 0
  let pending: Promise<void> | undefined

  function resolve(value?: TrialEligibility) {
    generation++
    pending = undefined
    eligibility.value = value
  }

  function refresh() {
    if (!userId() || eligibility.value === 'already_applied' || eligibility.value === 'recharged') return Promise.resolve()
    if (pending) return pending
    const current = generation
    pending = visitorSupport.trialEligibility().then(result => {
      if (generation === current) eligibility.value = result.eligibility
    }).catch(() => {
      if (generation === current) eligibility.value = undefined
    }).finally(() => {
      if (generation === current) pending = undefined
    })
    return pending
  }

  // 清除上一账号的结果，并忽略退出登录或切换账号之前发出的请求。
  watch(userId, () => { resolve(); void refresh() }, { immediate: true })
  const canClaim = computed(() => !userId() || eligibility.value === 'eligible')
  return { canClaim, refresh, resolve }
}

export const trialEligibilityKey: InjectionKey<ReturnType<typeof createTrialEligibility>> = Symbol('support-trial-eligibility')
