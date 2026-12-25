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

it.each([
  [true, 'Enter'], [false, 'ArrowRight'], [true, 'overlay'], [true, 'button'], [true, 'create']
] as const)('等待公告关闭后可空表单浏览，不代为创建（路由开启：%s，入口：%s）', async (enabled, entry) => {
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
  const key = async (name: string, target: EventTarget = document) => {
    const event = new KeyboardEvent('keydown', { key: name, bubbles: true, cancelable: true })
    expect(target.dispatchEvent(event)).toBe(false)
    await vi.advanceTimersByTimeAsync(500)
  }
  const blank = async () => {
    document.querySelector('.driver-overlay path')!.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await vi.advanceTimersByTimeAsync(500)
  }
  const next = async () => {
    const btn = document.querySelector<HTMLButtonElement>('.key-guide-popover .driver-popover-next-btn')
    expect(btn?.textContent?.trim()).toBe(store.getDriverInstance()?.isLastStep() ? 'onboarding.navigation.finish' : 'common.next')
    btn!.click()
    await vi.advanceTimersByTimeAsync(500)
  }
  try {
    await vi.advanceTimersByTimeAsync(1200)
    expect(store.isDriverActive()).toBe(false)
    expect(guidePending(12)).toBe(true)
    wrapper.vm.notice = false
    await vi.advanceTimersByTimeAsync(1100)
    expect(guidePending(12)).toBe(false)
    expect(router.currentRoute.value.path).toBe('/')
    const advance = entry === 'button' ? next : blank
    await advance()
    expect(router.currentRoute.value.path).toBe('/keys')
    expect(document.querySelector('.driver-popover-close-btn')).toBeNull()
    if (entry === 'create') await wrapper.get('button').trigger('click')
    else if (entry === 'overlay') await blank()
    else if (entry === 'button') await next()
    else await key(entry, document.querySelector('.driver-popover-next-btn')!)
    await vi.advanceTimersByTimeAsync(1000)
    expect(store.isCurrentStep('[data-tour="key-form-name"]')).toBe(true)
    const invalid = vi.fn()
    const submitted = vi.fn()
    wrapper.get('input').element.addEventListener('invalid', invalid)
    wrapper.get('form').element.addEventListener('submit', submitted)
    const routeSteps = enabled ? ['route-smart', 'route-manual', 'route-cross-model'] : []
    for (const id of [...routeSteps, 'key-form-group']) {
      if (entry !== 'button' && id === routeSteps[0]) await key('Enter', wrapper.get('input').element)
      else await next()
      expect(store.isCurrentStep(`[data-tour="${id}"]`)).toBe(true)
    }
    if (!enabled) {
      expect(document.querySelector('.key-guide-popover .driver-popover-description')?.textContent)
        .toContain('onboarding.user.singleGroup.description')
    }
    await advance()
    expect(store.isCurrentStep('[data-tour="key-form-submit"]')).toBe(true)
    if (entry === 'button') await next()
    else await key('Enter', wrapper.get('[data-tour="key-form-submit"]').element)
    expect(store.getDriverInstance()?.getActiveIndex()).toBe(8)
    if (entry === 'button') await next()
    else await key('ArrowRight', document.querySelector('.driver-popover-next-btn')!)
    expect(store.getDriverInstance()?.getActiveIndex()).toBe(9)
    expect(invalid).not.toHaveBeenCalled()
    expect(submitted).not.toHaveBeenCalled()
    expect(wrapper.get('input').element.required).toBe(true)
    await blank()
    expect(store.isDriverActive()).toBe(true)
    if (enabled && entry !== 'button') await key('Escape')
    else await next()
    expect(store.isDriverActive()).toBe(false)
    expect(wrapper.find('form').exists()).toBe(true)
  } finally {
    store.getDriverInstance()?.destroy()
    wrapper.unmount()
  }
})
