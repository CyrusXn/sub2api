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
  [true, 'Enter'], [false, 'ArrowRight'], [true, 'overlay'], [true, 'button'], [true, 'create'], [true, 'cancel']
] as const)('等待弹窗就绪，校验必填项且不代为创建（路由开启：%s，入口：%s）', async (enabled, entry) => {
  vi.useFakeTimers()
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(new DOMRect(10, 10, 100, 40))
  const router = createRouter({ history: createMemoryHistory(), routes: ['/', '/keys'].map(path => ({ path, component: {} })) })
  await router.push('/')
  noteGuideLogin({ id: 12, role: 'user' } as User, true)
  const wrapper = mount({
    setup() {
      useOnboardingTour({ autoStart: true })
      return { open: ref(false), notice: ref(true), busy: ref(entry !== 'create'), valid: ref(false), enabled }
    },
    template: `<div>
      <div v-if="notice" role="dialog" />
      <button data-tour="keys-create-btn" @click="open = true">创建</button>
      <form v-if="open" class="modal-enter-active">
        <input data-tour="key-form-name" required pattern=".*\\S.*" />
        <div data-tour="key-form-group" :aria-busy="busy" :data-valid="valid" :data-single-group="enabled ? undefined : ''">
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
    const overlay = document.querySelector('.driver-overlay')
    if (entry === 'create') await wrapper.get('button').trigger('click')
    else if (entry === 'overlay') await blank()
    else if (entry === 'button' || entry === 'cancel') await next()
    else await key(entry, document.querySelector('.driver-popover-next-btn')!)
    await vi.advanceTimersByTimeAsync(600)
    expect(store.isCurrentStep('[data-tour="keys-create-btn"]')).toBe(true)
    expect(document.querySelector('.driver-overlay')).toBe(overlay)
    expect(overlay?.classList.contains('key-guide-waiting')).toBe(true)
    wrapper.get('form').element.classList.remove('modal-enter-active')
    if (wrapper.vm.busy) {
      await blank()
      expect(store.isCurrentStep('[data-tour="keys-create-btn"]')).toBe(true)
      expect(overlay?.classList.contains('key-guide-waiting')).toBe(true)
    }
    if (entry === 'cancel') await key('Escape')
    wrapper.vm.busy = false
    await vi.advanceTimersByTimeAsync(1000)
    if (entry === 'cancel') {
      expect(store.isDriverActive()).toBe(false)
      expect(document.querySelector('.driver-overlay')).toBeNull()
      return
    }
    expect(document.querySelector('.driver-overlay')).toBe(overlay)
    expect(overlay?.classList.contains('key-guide-waiting')).toBe(false)
    expect(store.isCurrentStep('[data-tour="key-form-name"]')).toBe(true)
    const invalid = vi.fn()
    const submitted = vi.fn()
    wrapper.get('input').element.addEventListener('invalid', invalid)
    wrapper.get('form').element.addEventListener('submit', submitted)
    await advance()
    expect(store.isCurrentStep('[data-tour="key-form-name"]')).toBe(true)
    expect(invalid).toHaveBeenCalledOnce()
    await wrapper.get('input').setValue('   ')
    await key('Enter', wrapper.get('input').element)
    expect(store.isCurrentStep('[data-tour="key-form-name"]')).toBe(true)
    await wrapper.get('input').setValue('日常编程')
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
    await key('ArrowRight')
    expect(store.isCurrentStep('[data-tour="key-form-group"]')).toBe(true)
    wrapper.vm.valid = true
    await vi.advanceTimersByTimeAsync(20)
    await advance()
    expect(store.isCurrentStep('[data-tour="key-form-submit"]')).toBe(true)
    if (entry === 'button') await next()
    else await key('Enter', wrapper.get('[data-tour="key-form-submit"]').element)
    expect(store.getDriverInstance()?.getActiveIndex()).toBe(8)
    if (entry === 'button') await next()
    else await key('ArrowRight', document.querySelector('.driver-popover-next-btn')!)
    expect(store.getDriverInstance()?.getActiveIndex()).toBe(9)
    expect(invalid).toHaveBeenCalledTimes(2)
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
