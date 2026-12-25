import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { ref } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, expect, it, vi } from 'vitest'
import { useOnboardingStore } from '@/stores/onboarding'
import { guidePending, noteGuideLogin } from '@/utils/keyGuide'
import type { User } from '@/types'
import { useOnboardingTour } from '../useOnboardingTour'

vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 12, role: 'user' } }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

afterEach(() => {
  useOnboardingStore().getDriverInstance()?.destroy()
  vi.restoreAllMocks()
  vi.useRealTimers()
  sessionStorage.clear()
  localStorage.clear()
})

it.each([true, false])('等待公告关闭再欢迎，确认后引导创建和提交密钥（路由开启：%s）', async (enabled) => {
  vi.useFakeTimers()
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(new DOMRect(10, 10, 100, 40))
  const router = createRouter({ history: createMemoryHistory(), routes: ['/', '/keys'].map(path => ({ path, component: {} })) })
  await router.push('/')
  noteGuideLogin({ id: 12, role: 'user' } as User, true)
  const wrapper = mount({
    setup() {
      useOnboardingTour({ autoStart: true })
      return { open: ref(false), notice: ref(true), enabled }
    },
    template: `<div>
      <div v-if="notice" role="dialog" />
      <button data-tour="keys-create-btn" @click="open = true">创建</button>
      <form v-if="open">
        <input data-tour="key-form-name" required />
        <div data-tour="key-form-group" data-valid="false" :data-single-group="enabled ? undefined : ''">
        <template v-if="enabled">
          <button type="button" data-tour="route-smart" /><button type="button" data-tour="route-manual" />
          <div data-tour="route-cross-model" />
        </template>
        </div>
        <button data-tour="key-form-submit" type="submit" />
      </form>
    </div>`
  }, { attachTo: document.body, global: { plugins: [createPinia(), router] } })
  const store = useOnboardingStore()
  const next = async () => {
    const btn = document.querySelector<HTMLButtonElement>('.key-guide-popover .driver-popover-next-btn')
    expect(btn).not.toBeNull()
    btn!.click()
    await vi.advanceTimersByTimeAsync(100)
  }
  try {
    await vi.advanceTimersByTimeAsync(1200)
    expect(store.isDriverActive()).toBe(false)
    expect(guidePending(12)).toBe(true)
    wrapper.vm.notice = false
    await vi.advanceTimersByTimeAsync(1100)
    expect(guidePending(12)).toBe(false)
    expect(router.currentRoute.value.path).toBe('/')
    await next()
    expect(router.currentRoute.value.path).toBe('/keys')
    expect(document.querySelector('.driver-popover-next-btn')).toBeNull()
    const create = wrapper.get('button')
    const enter = new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true })
    expect(create.element.dispatchEvent(enter)).toBe(true)
    await create.trigger('click')
    await vi.advanceTimersByTimeAsync(1000)
    await next()
    expect(store.isCurrentStep('[data-tour="key-form-name"]')).toBe(true)
    await wrapper.get('input').setValue('日常编程')
    const routeSteps = enabled ? ['route-smart', 'route-manual', 'route-cross-model'] : []
    for (const id of [...routeSteps, 'key-form-group', 'key-form-group']) {
      await next()
      expect(store.isCurrentStep(`[data-tour="${id}"]`)).toBe(true)
    }
    wrapper.get('[data-tour="key-form-group"]').element.setAttribute('data-valid', 'true')
    await next()
    expect(store.isCurrentStep('[data-tour="key-form-submit"]')).toBe(true)
    expect(document.querySelector('.driver-popover-next-btn')).toBeNull()
    expect(document.querySelector('.driver-popover-prev-btn')).toBeNull()
  } finally {
    store.getDriverInstance()?.destroy()
    wrapper.unmount()
  }
})
