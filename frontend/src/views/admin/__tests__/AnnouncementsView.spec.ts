import { afterEach, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, shallowMount } from '@vue/test-utils'
import AnnouncementsView from '../AnnouncementsView.vue'

const create = vi.hoisted(() => vi.fn())
vi.mock('@/api/admin', () => ({
  adminAPI: {
    groups: { getAll: async () => [] },
    announcements: {
      list: async () => ({ items: [{ id: 1, targeting: { any_of: [] } }], total: 1, pages: 1 }),
      create,
    },
  },
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }) }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key }),
}))
enableAutoUnmount(afterEach)

async function mountView() {
  const wrapper = shallowMount(AnnouncementsView, {
    global: {
      stubs: {
        AppLayout: { template: '<slot />' },
        TablePageLayout: { template: '<slot name="filters" /><slot name="table" />' },
        DataTable: { props: ['data'], template: '<div><slot v-if="data.length" name="cell-actions" :row="data[0]" /></div>' },
        BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
      },
    },
  })
  await flushPromises()
  return wrapper
}

it('每次新建公告默认勾选首页公开，允许取消，保存时仍为草稿', async () => {
  const wrapper = await mountView()
  const open = () => wrapper.get('button.btn-primary').trigger('click')
  const checkbox = () => wrapper.get<HTMLInputElement>('input[type="checkbox"]')
  await open()
  expect(checkbox().element.checked).toBe(true)
  await checkbox().setValue(false)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(create.mock.lastCall?.[0].targeting).not.toHaveProperty('public_on_home')
  await open()
  expect(checkbox().element.checked).toBe(true)
  await wrapper.get('form').trigger('submit')
  expect(create.mock.lastCall?.[0]).toMatchObject({ status: 'draft', targeting: { public_on_home: true } })
})

it('编辑不公开的公告保留原设置，选择定向时取消并禁用首页公开', async () => {
  const wrapper = await mountView()
  await wrapper.get('button[title="common.edit"]').trigger('click')
  const checkbox = wrapper.get<HTMLInputElement>('input[type="checkbox"]')
  expect(checkbox.element.checked).toBe(false)
  await checkbox.setValue(true)
  wrapper.getComponent({ name: 'AnnouncementTargetingEditor' }).vm.$emit('update:modelValue', { any_of: [{ all_of: [] }] })
  await flushPromises()
  expect(checkbox.element.checked).toBe(false)
  expect(checkbox.element.disabled).toBe(true)
})
