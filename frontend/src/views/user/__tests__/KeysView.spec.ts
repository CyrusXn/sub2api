import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'

import type { ApiKey } from '@/types'
import { keysAPI } from '@/api'
import KeysView from '../KeysView.vue'

const {
  listKeys,
  updateKey,
  getPublicSettings,
  getDashboardApiKeysUsage,
  getAvailableGroups,
  getUserGroupRates,
  showError,
  showSuccess,
  copyToClipboard,
  isCurrentStep,
  nextStep,
} = vi.hoisted(() => ({
  listKeys: vi.fn(),
  updateKey: vi.fn(),
  getPublicSettings: vi.fn(),
  getDashboardApiKeysUsage: vi.fn(),
  getAvailableGroups: vi.fn(),
  getUserGroupRates: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn(),
  copyToClipboard: vi.fn(),
  isCurrentStep: vi.fn(),
  nextStep: vi.fn(),
}))

const messages: Record<string, string> = {
  'common.actions': 'Actions',
  'common.name': 'Name',
  'common.refresh': 'Refresh',
  'common.status': 'Status',
  'keys.apiKey': 'API Key',
  'keys.allGroups': 'All Groups',
  'keys.allStatus': 'All Status',
  'keys.columnSettings': 'Column Settings',
  'keys.createKey': 'Create API Key',
  'keys.created': 'Created',
  'keys.expiresAt': 'Expires',
  'keys.group': 'Group',
  'keys.id': 'ID',
  'keys.currentConcurrency': 'Current Concurrency',
  'keys.lastUsedAt': 'Last Used',
  'keys.lastUsedIP': 'Last Used IP',
  'keys.rateLimitColumn': 'Rate Limit',
  'keys.searchPlaceholder': 'Search name or key...',
  'keys.status.active': 'Active',
  'keys.status.expired': 'Expired',
  'keys.status.inactive': 'Inactive',
  'keys.status.quota_exhausted': 'Quota exhausted',
  'keys.usage': 'Usage',
}

vi.mock('@/api', () => ({
  keysAPI: {
    list: listKeys,
    create: vi.fn(),
    previewRouting: vi.fn(),
    routingStatus: vi.fn(),
    update: updateKey,
    delete: vi.fn(),
    toggleStatus: vi.fn(),
  },
  authAPI: {
    getPublicSettings,
  },
  usageAPI: {
    getDashboardApiKeysUsage,
  },
  userGroupsAPI: {
    getAvailable: getAvailableGroups,
    getUserGroupRates,
  },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError,
    showSuccess,
  }),
}))

vi.mock('@/stores/onboarding', () => ({
  useOnboardingStore: () => ({
    getDriverInstance: () => null,
    isCurrentStep,
    nextStep,
  }),
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({
    copyToClipboard,
  }),
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => messages[key] ?? key,
    }),
  }
})

const createApiKey = (): ApiKey => ({
  id: 1,
  user_id: 1,
  key: 'sk-test-key',
  name: 'test-key',
  group_id: null,
  status: 'active',
  ip_whitelist: [],
  ip_blacklist: [],
  last_used_at: null,
  last_used_ip: null,
  quota: 0,
  quota_used: 0,
  expires_at: null,
  created_at: '2026-06-27T00:00:00Z',
  updated_at: '2026-06-27T00:00:00Z',
  current_concurrency: 3,
  rate_limit_5h: 0,
  rate_limit_1d: 0,
  rate_limit_7d: 0,
  usage_5h: 0,
  usage_1d: 0,
  usage_7d: 0,
  window_5h_start: null,
  window_1d_start: null,
  window_7d_start: null,
  reset_5h_at: null,
  reset_1d_at: null,
  reset_7d_at: null,
})

const AppLayoutStub = {
  template: '<div><slot /></div>',
}

const TablePageLayoutStub = {
  template: `
    <div>
      <slot name="filters" />
      <slot name="actions" />
      <slot name="table" />
      <slot name="pagination" />
    </div>
  `,
}

const DataTableStub = {
  name: 'DataTable',
  props: { columns: Array, data: Array, selectedKeys: Array, selectable: Boolean, loading: Boolean, columnWidthStorageKey: String, columnOrderStorageKey: String },
  emits: ['sort', 'update:selectedKeys'],
  template: `
    <div>
      <div data-test="columns">{{ columns.map((col) => col.key).join(',') }}</div>
      <div data-test="columns-meta">{{ JSON.stringify(columns.map((col) => ({ key: col.key, sortable: !!col.sortable, width: col.width }))) }}</div>
      <button data-test="sort-current-concurrency" @click="$emit('sort', 'current_concurrency', 'asc')">
        Sort Current Concurrency
      </button>
      <div v-for="row in data" :key="row.id" :data-row-id="row.id">
        <div
          v-if="columns.some((col) => col.key === 'id')"
          data-test="key-id"
        >
          <slot name="cell-id" :value="row.id" :row="row" />
        </div>
        <slot name="cell-name" :value="row.name" :row="row" />
        <div v-if="columns.some((col) => col.key === 'key')" data-test="key-cell">
          <slot name="cell-key" :value="row.key" :row="row" />
        </div>
        <div data-test="group-cell"><slot name="cell-group" :row="row" /></div>
        <div data-test="row-actions"><slot name="cell-actions" :row="row" /></div>
        <div data-test="current-concurrency">
          <slot name="cell-current_concurrency" :value="row.current_concurrency" :row="row" />
        </div>
        <div data-test="usage">
          <slot name="cell-usage" :row="row" />
        </div>
        <div
          v-if="columns.some((col) => col.key === 'last_used_ip')"
          data-test="last-used-ip"
        >
          <slot name="cell-last_used_ip" :value="row.last_used_ip" :row="row" />
        </div>
      </div>
      <slot name="empty" />
    </div>
  `,
}

const SelectStub = {
  name: 'Select',
  props: ['modelValue', 'options'],
  emits: ['update:modelValue'],
  template: '<select :value="modelValue" @change="$emit(\'update:modelValue\', $event.target.value)"></select>',
}

const SearchInputStub = {
  name: 'SearchInput',
  props: ['modelValue'],
  emits: ['update:modelValue', 'search'],
  template: '<input :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />',
}

const PaginationStub = {
  name: 'Pagination',
  props: ['page', 'total', 'pageSize'],
  emits: ['update:page', 'update:pageSize'],
  template: `
    <div>
      <button data-test="page-size-50" @click="$emit('update:pageSize', 50)">50</button>
      <button data-test="page-2" @click="$emit('update:page', 2)">Page 2</button>
    </div>
  `,
}

const IconStub = {
  props: ['name'],
  template: '<span data-test="icon">{{ name }}</span>',
}

const mountView = async (path = '/keys') => {
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/keys', component: { template: '<div />' } },
    { path: '/workspace', component: { template: '<div />' } },
  ] })
  await router.push(path)
  await router.isReady()
  const wrapper = mount(KeysView, {
    global: {
      plugins: [router],
      stubs: {
        AppLayout: AppLayoutStub,
        TablePageLayout: TablePageLayoutStub,
        DataTable: DataTableStub,
        Pagination: PaginationStub,
        BaseDialog: {
          props: ['show', 'title'],
          emits: ['close'],
          template: '<div v-if="show" role="dialog"><button data-test="close-dialog" @click="$emit(\'close\')">Close</button><slot /><slot name="footer" /></div>',
        },
        ConfirmDialog: true,
        EmptyState: true,
        Select: SelectStub,
        SearchInput: SearchInputStub,
        Icon: IconStub,
        UseKeyModal: true,
        KeyTestModal: true,
        BulkEditKeysModal: true,
        EndpointPopover: true,
        GroupBadge: true,
        GroupOptionItem: true,
        Teleport: true,
      },
    },
  })
  await flushPromises()
  await nextTick()
  return wrapper
}

const visibleColumnKeys = (wrapper: VueWrapper) =>
  wrapper.get('[data-test="columns"]').text().split(',').filter(Boolean)

const visibleColumnMeta = (wrapper: VueWrapper): Array<{ key: string; sortable: boolean; width?: number }> =>
  JSON.parse(wrapper.get('[data-test="columns-meta"]').text())

const getButtonByText = (wrapper: VueWrapper, text: string) => {
  const button = wrapper.findAll('button').find((item) => item.text().includes(text))
  if (!button) {
    throw new Error(`Button not found: ${text}`)
  }
  return button
}

describe('user KeysView column settings', () => {
  beforeEach(() => {
    localStorage.clear()

    listKeys.mockReset()
    updateKey.mockReset()
    vi.mocked(keysAPI.create).mockReset()
    vi.mocked(keysAPI.routingStatus).mockReset().mockResolvedValue({ enabled: true })
    vi.mocked(keysAPI.previewRouting).mockReset().mockResolvedValue({ group_ids: [1, 2], models: ['a', 'b'] })
    getPublicSettings.mockReset()
    getDashboardApiKeysUsage.mockReset()
    getAvailableGroups.mockReset()
    getUserGroupRates.mockReset()
    showError.mockReset()
    showSuccess.mockReset()
    copyToClipboard.mockReset()
    isCurrentStep.mockReset()
    nextStep.mockReset()

    listKeys.mockResolvedValue({
      items: [createApiKey()],
      total: 1,
      page: 1,
      page_size: 20,
      pages: 1,
    })
    getPublicSettings.mockResolvedValue({})
    getDashboardApiKeysUsage.mockResolvedValue({ stats: {} })
    getAvailableGroups.mockResolvedValue([])
    getUserGroupRates.mockResolvedValue({})
    isCurrentStep.mockReturnValue(false)
  })

  it.each(['https://ai.example.com', 'https://api.example.com', 'http://localhost:5173'])(
    '使用和测试密钥均跟随页面地址 %s，默认端点展示不变', async (origin) => {
      vi.stubGlobal('location', new URL(`${origin}/keys?tab=all`))
      getPublicSettings.mockResolvedValue({ api_base_url: 'https://default.example.com' })
      const wrapper = await mountView()
      try {
        await getButtonByText(wrapper, 'keys.useKey').trigger('click')
        expect(wrapper.findComponent({ name: 'UseKeyModal' }).props('baseUrl')).toBe(origin)
        await getButtonByText(wrapper, 'keys.testModal.action').trigger('click')
        expect(wrapper.findComponent({ name: 'KeyTestModal' }).props('baseUrl')).toBe(origin)
        expect(wrapper.findComponent({ name: 'EndpointPopover' }).props('apiBaseUrl'))
          .toBe('https://default.example.com')
      } finally {
        wrapper.unmount()
        vi.unstubAllGlobals()
      }
    }
  )

  it.each([
    ['anthropic', 'claude', ''],
    ['openai', 'codex', '', false],
    ['openai', 'codex', '', true],
    ['gemini', 'gemini', ''],
    ['grok', 'grokbuild', '/v1'],
    ['antigravity', 'claude', '/antigravity'],
    ['antigravity', 'gemini', '/antigravity'],
  ] as const)('CC Switch 的 %s/%s 导入使用页面地址并保留平台路径', async (platform, client, suffix, websocket) => {
    const origin = 'https://ai.example.com:8443'
    vi.stubGlobal('location', new URL(`${origin}/keys`))
    const open = vi.spyOn(window, 'open').mockImplementation(() => null)
    vi.spyOn(document, 'hasFocus').mockReturnValue(false)
    getPublicSettings.mockResolvedValue({ api_base_url: 'https://default.example.com' })
    const key = { ...createApiKey(), group: { platform, name: 'Test group' } } as ApiKey
    listKeys.mockResolvedValue({ items: [key], total: 1, page: 1, page_size: 20, pages: 1 })
    const wrapper = await mountView()
    try {
      await getButtonByText(wrapper, 'keys.importToCcSwitch').trigger('click')
      if (platform === 'antigravity') {
        await getButtonByText(wrapper, client === 'gemini' ? 'keys.ccsClientSelect.geminiCli' : 'keys.ccsClientSelect.claudeCode').trigger('click')
      } else if (platform === 'openai') {
        await getButtonByText(wrapper, websocket ? 'keys.ccsClientSelect.codexWebSocket' : 'keys.ccsClientSelect.codexHttp').trigger('click')
      }
      expect(open).toHaveBeenCalledTimes(1)
      const params = new URL(String(open.mock.calls[0][0])).searchParams
      expect(params.get('homepage')).toBe(origin)
      expect(params.get('endpoint')).toBe(`${origin}${suffix}`)
      expect(params.get('app')).toBe(client)
      if (platform === 'openai') {
        expect(JSON.parse(atob(params.get('config')!)).config).toContain(`supports_websockets = ${websocket}`)
      }
    } finally {
      wrapper.unmount()
      vi.restoreAllMocks()
      vi.unstubAllGlobals()
    }
  })

  it('操作栏按顺序显示五个入口，禁用和删除收进更多，测试使用当前行密钥', async () => {
    const wrapper = await mountView()
    const actions = wrapper.get('[data-test="row-actions"]')
    expect(actions.findAll('button').map(button => button.get('span.text-xs').text())).toEqual([
      'keys.useKey', 'keys.importToCcSwitch', 'common.edit', 'keys.testModal.action', 'common.more'
    ])
    await getButtonByText(wrapper, 'keys.testModal.action').trigger('click')
    expect(wrapper.findComponent({ name: 'KeyTestModal' }).props('apiKey')).toMatchObject({ id: 1, key: 'sk-test-key' })
    await getButtonByText(wrapper, 'common.more').trigger('click')
    expect(wrapper.findAll('[role="menuitem"]').map(button => button.text())).toEqual([
      expect.stringContaining('keys.disable'), expect.stringContaining('common.delete')
    ])
    await wrapper.findAll('[role="menuitem"]')[1].trigger('click')
    expect(wrapper.find('[role="menu"]').exists()).toBe(false)
    expect(wrapper.findAllComponents({ name: 'ConfirmDialog' }).some(dialog => dialog.props('show') === true)).toBe(true)
    wrapper.unmount()
  })

  it.each([
    { platform: 'openai', choice: 'codexHttp', app: 'codex', webSocket: false },
    { platform: 'openai', choice: 'codexWebSocket', app: 'codex', webSocket: true },
    { platform: 'antigravity', choice: 'geminiCli', app: 'gemini', webSocket: undefined },
  ])('imports a $platform key to CC Switch after choosing $choice', async ({ platform, choice, app, webSocket }) => {
    listKeys.mockResolvedValueOnce({
      items: [{ ...createApiKey(), group_id: 1, group: { id: 1, name: 'Test group', platform } }],
      total: 1,
      page: 1,
      page_size: 20,
      pages: 1,
    })
    const wrapper = await mountView()
    const open = vi.spyOn(window, 'open').mockReturnValue(null)

    try {
      const importButton = getButtonByText(wrapper, 'keys.importToCcSwitch')
      await importButton.trigger('click')
      expect(wrapper.find('[role="dialog"]').exists()).toBe(true)
      await wrapper.get('[data-test="close-dialog"]').trigger('click')
      expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
      expect(open).not.toHaveBeenCalled()

      await importButton.trigger('click')
      await getButtonByText(wrapper, `keys.ccsClientSelect.${choice}`).trigger('click')
      expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
      expect(open).toHaveBeenCalledTimes(1)
      expect(open).toHaveBeenCalledWith(expect.stringMatching(/^ccswitch:\/\/v1\/import\?/), '_self')
      const params = new URL(open.mock.calls[0][0] as string).searchParams
      expect(params.get('app')).toBe(app)

      if (webSocket === undefined) {
        expect(params.get('endpoint')).toBe(`${window.location.origin}/antigravity`)
        expect(params.has('config')).toBe(false)
      } else {
        const { config } = JSON.parse(atob(params.get('config') || '')) as { config: string }
        const [, provider] = config.split('[model_providers.sub2api]\n')
        expect(provider).toContain(`\nsupports_websockets = ${webSocket}\n`)
        expect(provider).toContain(`base_url = "${window.location.origin}"`)
        expect(provider).toContain('experimental_bearer_token = "sk-test-key"')
      }
    } finally {
      open.mockRestore()
      wrapper.unmount()
    }
  })

  it.each([
    { choice: 'claudeCode', app: 'claude' },
    { choice: 'codexHttp', app: 'codex' },
    { choice: 'geminiCli', app: 'gemini' },
  ])('imports a composite key to CC Switch as $app after choosing $choice', async ({ choice, app }) => {
    listKeys.mockResolvedValueOnce({
      items: [{ ...createApiKey(), group_id: 1, group: { id: 1, name: 'Composite group', platform: 'composite' } }],
      total: 1,
      page: 1,
      page_size: 20,
      pages: 1,
    })
    const wrapper = await mountView()
    const open = vi.spyOn(window, 'open').mockReturnValue(null)

    try {
      await getButtonByText(wrapper, 'keys.importToCcSwitch').trigger('click')
      expect(wrapper.find('[role="dialog"]').exists()).toBe(true)
      expect(open).not.toHaveBeenCalled()
      const dialogText = wrapper.get('[role="dialog"]').text()
      expect(dialogText).toContain('keys.ccsClientSelect.claudeCode')
      expect(dialogText).toContain('keys.ccsClientSelect.codexHttp')
      expect(dialogText).toContain('keys.ccsClientSelect.geminiCli')
      expect(dialogText).not.toContain('keys.ccsClientSelect.codexWebSocket')

      await getButtonByText(wrapper, `keys.ccsClientSelect.${choice}`).trigger('click')
      expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
      expect(open).toHaveBeenCalledTimes(1)
      const params = new URL(open.mock.calls[0][0] as string).searchParams
      expect(params.get('app')).toBe(app)

      if (app === 'claude' || app === 'gemini') {
        expect(params.get('endpoint')).toBe(window.location.origin)
        expect(params.has('config')).toBe(false)
      } else {
        const { config } = JSON.parse(atob(params.get('config') || '')) as { config: string }
        const [, provider] = config.split('[model_providers.sub2api]\n')
        expect(provider).toContain('\nsupports_websockets = false\n')
        expect(provider).toContain(`base_url = "${window.location.origin}"`)
      }
    } finally {
      open.mockRestore()
      wrapper.unmount()
    }
  })

  it.each([
    { initialStatus: 'quota_exhausted', status: 'active', formStatus: 'active' },
    { initialStatus: 'inactive', status: 'inactive', formStatus: 'inactive' },
    { initialStatus: 'active', status: 'active', formStatus: 'inactive' },
  ] as const)('syncs quota reset from $initialStatus to $status with form status $formStatus', async ({ initialStatus, status, formStatus }) => {
    const key: ApiKey = {
      ...createApiKey(), group_id: 1, quota: 10, quota_used: 10,
      status: initialStatus,
    }
    listKeys.mockResolvedValueOnce({ items: [key], total: 1, page: 1, page_size: 20, pages: 1 })
    updateKey.mockResolvedValue({ ...key, status, quota_used: 0 })
    const wrapper = await mountView()
    await getButtonByText(wrapper, 'common.edit').trigger('click')
    await wrapper.get('[data-tour="key-form-name"]').setValue('Unsaved name')
    const statusSelect = wrapper.findAllComponents({ name: 'Select' })
      .find((select) => select.props('options').length === 2 &&
        select.props('options')[0].value === 'active')!
    statusSelect.vm.$emit('update:modelValue', 'inactive')
    await wrapper.get('button[title="keys.resetQuotaUsed"]').trigger('click')
    const confirmation = wrapper.findAllComponents({ name: 'ConfirmDialog' })
      .find((dialog) => dialog.props('title') === 'keys.resetQuotaTitle')!
    confirmation.vm.$emit('confirm')
    await flushPromises()

    expect(updateKey).toHaveBeenNthCalledWith(1, key.id, { reset_quota: true })
    expect(wrapper.findComponent({ name: 'DataTable' }).props('data')[0])
      .toMatchObject({ status, quota_used: 0 })
    expect(statusSelect.props('modelValue')).toBe(formStatus)
    expect((wrapper.get('[data-tour="key-form-name"]').element as HTMLInputElement).value)
      .toBe('Unsaved name')

    await wrapper.get('#key-form').trigger('submit')
    await flushPromises()
    expect(updateKey).toHaveBeenNthCalledWith(2, key.id, expect.objectContaining({ name: 'Unsaved name', status: formStatus }))
    wrapper.unmount()
  })

  it('uses the default API key columns with low-frequency columns hidden', async () => {
    const wrapper = await mountView()

    expect(visibleColumnKeys(wrapper)).toEqual([
      'name',
      'key',
      'group',
      'current_concurrency',
      'usage',
      'expires_at',
      'status',
      'created_at',
      'actions',
    ])
    expect(visibleColumnKeys(wrapper)).not.toContain('rate_limit')
    expect(visibleColumnKeys(wrapper)).not.toContain('last_used_at')
    expect(visibleColumnKeys(wrapper)).not.toContain('last_used_ip')
    expect(visibleColumnKeys(wrapper)).not.toContain('id')
    expect(visibleColumnMeta(wrapper).find((column) => column.key === 'actions')?.width).toBe(320)

    const table = wrapper.getComponent(DataTableStub)
    expect(table.props('columnWidthStorageKey')).toBe('api-key-table-column-widths:v2')
    expect(table.props('columnOrderStorageKey')).toBe('api-key-table-column-order')
  })

  it('opens bulk editing with only selected visible keys', async () => {
    const wrapper = await mountView()
    const table = wrapper.findComponent({ name: 'DataTable' })
    expect(table.props('selectable')).toBe(true)
    table.vm.$emit('update:selectedKeys', [1, 99])
    await nextTick()
    await wrapper.get('[data-test="bulk-edit-keys"]').trigger('click')
    const modal = wrapper.findComponent({ name: 'BulkEditKeysModal' })
    expect(modal.props('show')).toBe(true)
    expect(modal.props('selectedKeys').map((key: ApiKey) => key.id)).toEqual([1])
    wrapper.unmount()
  })

  it.each(['filter', 'page size', 'sort'])('clears selection on %s changes', async (change) => {
    const wrapper = await mountView()
    const table = wrapper.findComponent({ name: 'DataTable' })
    table.vm.$emit('update:selectedKeys', [1])
    await nextTick()
    if (change === 'filter') {
      wrapper.findComponent({ name: 'SearchInput' }).vm.$emit('search')
    } else if (change === 'page size') {
      await wrapper.get('[data-test="page-size-50"]').trigger('click')
    } else {
      table.vm.$emit('sort', 'created_at', 'asc')
    }
    await flushPromises()
    expect(table.props('selectedKeys')).toEqual([])
    expect(wrapper.find('[data-test="bulk-edit-keys"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('removes successful keys from the selection and refreshes the table', async () => {
    listKeys.mockResolvedValue({
      items: [createApiKey(), { ...createApiKey(), id: 2, name: 'Second' }],
      total: 2, pages: 1
    })
    const wrapper = await mountView()
    const table = wrapper.findComponent({ name: 'DataTable' })
    table.vm.$emit('update:selectedKeys', [1, 2])
    await nextTick()
    await wrapper.get('[data-test="bulk-edit-keys"]').trigger('click')
    wrapper.findComponent({ name: 'BulkEditKeysModal' }).vm.$emit('updated', [1])
    await flushPromises()
    expect(listKeys).toHaveBeenCalledTimes(2)
    expect(table.props('selectedKeys')).toEqual([2])
    wrapper.unmount()
  })

  it('drops keys that are no longer visible after a refresh', async () => {
    const wrapper = await mountView()
    const table = wrapper.findComponent({ name: 'DataTable' })
    table.vm.$emit('update:selectedKeys', [1])
    await nextTick()
    listKeys.mockResolvedValue({ items: [], total: 0, pages: 0 })
    await wrapper.get('button[title="Refresh"]').trigger('click')
    await flushPromises()
    expect(table.props('selectedKeys')).toEqual([])
    wrapper.unmount()
  })

  it('shows a hidden column when toggled and persists the preference', async () => {
    const wrapper = await mountView()

    await wrapper.get('button[title="Column Settings"]').trigger('click')
    await getButtonByText(wrapper, 'Rate Limit').trigger('click')
    await nextTick()

    expect(visibleColumnKeys(wrapper)).toContain('rate_limit')
    expect(localStorage.getItem('api-key-hidden-columns')).toBe(
      JSON.stringify(['id', 'last_used_at', 'last_used_ip'])
    )
    expect(localStorage.getItem('api-key-column-settings-version')).toBe('3')
  })

  it('shows the API key ID column when toggled', async () => {
    const wrapper = await mountView()

    await wrapper.get('button[title="Column Settings"]').trigger('click')
    await getButtonByText(wrapper, 'ID').trigger('click')
    await nextTick()

    expect(visibleColumnKeys(wrapper)).toContain('id')
    expect(wrapper.get('[data-test="key-id"]').text()).toBe('#1')
    expect(visibleColumnMeta(wrapper).find((column) => column.key === 'id')?.sortable).toBe(true)
  })

  it('shows the last used IP column when toggled', async () => {
    listKeys.mockResolvedValueOnce({
      items: [{ ...createApiKey(), last_used_ip: '203.0.113.10' }],
      total: 1,
      page: 1,
      page_size: 20,
      pages: 1,
    })
    const wrapper = await mountView()

    await wrapper.get('button[title="Column Settings"]').trigger('click')
    await getButtonByText(wrapper, 'Last Used IP').trigger('click')
    await nextTick()

    expect(visibleColumnKeys(wrapper)).toContain('last_used_ip')
    expect(wrapper.get('[data-test="last-used-ip"]').text()).toBe('203.0.113.10')
  })

  it('restores column preferences from localStorage on mount', async () => {
    localStorage.setItem('api-key-hidden-columns', JSON.stringify(['group', 'created_at']))
    localStorage.setItem('api-key-column-settings-version', '1')

    const wrapper = await mountView()

    expect(visibleColumnKeys(wrapper)).toEqual([
      'name',
      'key',
      'current_concurrency',
      'usage',
      'rate_limit',
      'expires_at',
      'status',
      'last_used_at',
      'actions',
    ])
    expect(localStorage.getItem('api-key-hidden-columns')).toBe(
      JSON.stringify(['group', 'created_at', 'last_used_ip', 'id'])
    )
    expect(localStorage.getItem('api-key-column-settings-version')).toBe('3')
  })

  it('does not include always-visible columns in the toggleable menu', async () => {
    const wrapper = await mountView()

    await wrapper.get('button[title="Column Settings"]').trigger('click')
    await nextTick()

    const columnMenuText = wrapper.text()
    expect(columnMenuText).toContain('API Key')
    expect(columnMenuText).toContain('ID')
    expect(columnMenuText).toContain('Current Concurrency')
    expect(columnMenuText).toContain('Rate Limit')
    expect(columnMenuText).toContain('Last Used IP')
    expect(columnMenuText).not.toContain('Name')
    expect(columnMenuText).not.toContain('Actions')
  })

  it('renders the current concurrency value', async () => {
    const wrapper = await mountView()

    expect(wrapper.get('[data-test="current-concurrency"]').text()).toBe('3')
  })

  it('marks current concurrency as sortable', async () => {
    const wrapper = await mountView()

    const currentConcurrencyColumn = visibleColumnMeta(wrapper).find(
      (column) => column.key === 'current_concurrency'
    )
    expect(currentConcurrencyColumn?.sortable).toBe(true)
  })

  it.each([
    { key: 'current_concurrency', order: 'asc' },
    { key: 'group', order: 'asc' },
    { key: 'group', order: 'desc' },
  ] as const)('keeps filters and resets pagination and selection when sorting $key $order', async ({ key, order }) => {
    getAvailableGroups.mockResolvedValue([{ id: 42, name: 'OpenAI' }])
    const wrapper = await mountView()

    await wrapper.get('[data-test="page-size-50"]').trigger('click')
    await flushPromises()

    await wrapper.findComponent({ name: 'SearchInput' }).vm.$emit('update:modelValue', 'target')
    await wrapper.findComponent({ name: 'SearchInput' }).vm.$emit('search')
    await flushPromises()

    const selects = wrapper.findAllComponents({ name: 'Select' })
    await selects[0].vm.$emit('update:modelValue', 42)
    await flushPromises()
    await selects[1].vm.$emit('update:modelValue', 'active')
    await flushPromises()

    await wrapper.get('[data-test="page-2"]').trigger('click')
    await flushPromises()
    const table = wrapper.findComponent({ name: 'DataTable' })
    table.vm.$emit('update:selectedKeys', [1])
    await nextTick()
    expect(table.props('selectedKeys')).toEqual([1])
    expect(visibleColumnMeta(wrapper).find((column) => column.key === key)?.sortable).toBe(true)
    listKeys.mockClear()

    table.vm.$emit('sort', key, order)
    await flushPromises()

    expect(table.props('selectedKeys')).toEqual([])
    expect(listKeys).toHaveBeenLastCalledWith(
      1,
      50,
      {
        search: 'target',
        status: 'active',
        group_id: 42,
        sort_by: key,
        sort_order: order,
      },
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
  })

  describe('create provider selection', () => {
    const platforms = ['anthropic', 'openai', 'kimi', 'zhipu', 'deepseek', 'minimax', 'gemini', 'grok', 'antigravity', 'composite', 'opencode_go', 'typesafe', 'command_code', 'cline', 'ollama_cloud']
    const availableGroups = platforms.map((platform, index) => ({
      id: index + 1,
      // Deliberately ambiguous names: classification must follow the platform.
      name: `Shared group ${index + 1}`,
      platform,
      rate_multiplier: 1,
      subscription_type: 'standard',
    }))
    const groupSelect = (wrapper: VueWrapper) => wrapper.findComponent('[data-test="add-route"]')
    const optionIds = (wrapper: VueWrapper) => groupSelect(wrapper).props('options').map((option: { value: number }) => option.value)
    const chooseProvider = (wrapper: VueWrapper, value: string) => {
      const input = wrapper.get<HTMLInputElement>(`input[name="key-provider"][value="${value}"]`)
      return input.setValue(!input.element.checked)
    }
    const openCreate = async (manual = true) => {
      const wrapper = await mountView()
      await wrapper.get('[data-tour="keys-create-btn"]').trigger('click')
      if (manual) await wrapper.get('[data-tour="route-manual"]').trigger('click')
      return wrapper
    }

    beforeEach(() => {
      getAvailableGroups.mockResolvedValue(availableGroups)
    })

    it('从工作台进入自动打开创建弹窗，成功后回到原视频 Tab', async () => {
      const wrapper = await mountView('/keys?returnTo=/workspace&tab=video')
      expect(wrapper.find('#key-form').exists()).toBe(true)
      await wrapper.get('[data-tour="key-form-name"]').setValue('Video key')
      vi.mocked(keysAPI.create).mockResolvedValue(createApiKey())
      await wrapper.get('#key-form').trigger('submit')
      await flushPromises()
      expect(wrapper.vm.$router.currentRoute.value.fullPath).toBe('/workspace?tab=video')
    })

    it('普通创建成功留在密钥列表，不回跳工作台', async () => {
      const wrapper = await openCreate(false)
      await wrapper.get('[data-tour="key-form-name"]').setValue('Normal key')
      vi.mocked(keysAPI.create).mockResolvedValue(createApiKey())
      await wrapper.get('#key-form').trigger('submit')
      await flushPromises()
      expect(wrapper.vm.$router.currentRoute.value.fullPath).toBe('/keys')
      expect(wrapper.find('#key-form').exists()).toBe(false)
    })

    it('携带回跳参数时编辑现有密钥仍留在列表', async () => {
      const wrapper = await mountView('/keys?returnTo=/workspace&tab=image')
      await wrapper.get('[data-test="close-dialog"]').trigger('click')
      await getButtonByText(wrapper, 'common.edit').trigger('click')
      await groupSelect(wrapper).vm.$emit('update:modelValue', 1)
      updateKey.mockResolvedValue(createApiKey())
      await wrapper.get('#key-form').trigger('submit')
      await flushPromises()
      expect(updateKey).toHaveBeenCalledOnce()
      expect(updateKey.mock.calls[0][1].routing).toEqual({ mode: 'manual', group_ids: [1], cross_model_fallback: false })
      expect(wrapper.vm.$router.currentRoute.value.path).toBe('/keys')
    })

    it('暂停路由时只能明确选择单组创建，不提交路由配置', async () => {
      vi.mocked(keysAPI.routingStatus).mockResolvedValue({ enabled: false })
      const wrapper = await openCreate(false)
      expect(wrapper.text()).not.toContain('keys.route.paused')
      expect(wrapper.find('[data-tour="route-smart"]').exists()).toBe(false)
      await wrapper.get('[data-tour="key-form-name"]').setValue('Single')
      await wrapper.get('#key-form').trigger('submit')
      expect(keysAPI.create).not.toHaveBeenCalled()
      wrapper.findComponent('#single-key-group').vm.$emit('update:modelValue', 2)
      await flushPromises()
      vi.mocked(keysAPI.create).mockResolvedValue(createApiKey())
      await wrapper.get('#key-form').trigger('submit')
      expect(vi.mocked(keysAPI.create).mock.calls[0][1]).toBe(2)
      expect(vi.mocked(keysAPI.create).mock.calls[0][8]).toBeUndefined()
      expect(keysAPI.previewRouting).not.toHaveBeenCalled()
    })

    it('暂停时编辑已有路由密钥不会降级为首选组', async () => {
      vi.mocked(keysAPI.routingStatus).mockResolvedValue({ enabled: false })
      listKeys.mockResolvedValue({ items: [{ ...createApiKey(), group_id: 2, routing: { mode: 'manual', group_ids: [2, 1] } }], total: 1 })
      const wrapper = await mountView()
      await getButtonByText(wrapper, 'common.edit').trigger('click')
      expect(wrapper.text()).not.toContain('keys.route.paused')
      expect(wrapper.find('#single-key-group').exists()).toBe(false)
      await wrapper.get('#key-form').trigger('submit')
      expect(updateKey.mock.calls[0][1]).not.toHaveProperty('routing')
      expect(updateKey.mock.calls[0][1]).not.toHaveProperty('group_id')
    })

    it('旧密钥仅改名时保留原本的单组授权方式', async () => {
      listKeys.mockResolvedValue({ items: [{ ...createApiKey(), group_id: 2 }], total: 1 })
      const wrapper = await mountView()
      await getButtonByText(wrapper, 'common.edit').trigger('click')
      await wrapper.get('[data-tour="key-form-name"]').setValue('Renamed')
      await wrapper.get('#key-form').trigger('submit')
      expect(updateKey.mock.calls[0][1]).not.toHaveProperty('routing')
      expect(updateKey.mock.calls[0][1]).not.toHaveProperty('group_id')
    })

    it.each([
      ['economy', 'coinStack', 'text-amber-800'],
      ['balanced', 'scale', 'text-indigo-700'],
      ['fast', 'gauge', 'text-sky-700'],
    ] as const)('智能分组 %s 在列表与编辑器显示同款图标和主题色', async (preference, icon, color) => {
      listKeys.mockResolvedValue({ items: [{ ...createApiKey(), group_id: 1, routing: { mode: 'smart', preference, cross_model_fallback: true } }], total: 1 })
      const wrapper = await mountView()
      const groupButton = wrapper.get('[data-test="group-cell"] button')
      expect(groupButton.text()).toContain('keys.selectGroup')
      expect(groupButton.text()).toContain(`keys.route.${preference}`)
      expect(groupButton.text()).toContain('keys.route.crossModelFallback')
      expect(groupButton.findAll('[data-test="icon"]').map(item => item.text())).toEqual([icon, 'sparkles', 'sort'])
      expect(groupButton.find('[class*="underline"]').exists()).toBe(false)
      expect(groupButton.find(`.${color}`).exists()).toBe(true)
      await groupButton.trigger('click')
      const card = wrapper.get(`[data-pref="${preference}"]`)
      expect(card.attributes('aria-pressed')).toBe('true')
      expect(card.get('[data-test="icon"]').text()).toBe(icon)
      expect(card.classes()).toContain(color)
      expect(updateKey).not.toHaveBeenCalled()
    })

    it('手动路由从列表打开排序编辑器，普通单组仍打开快捷分组选择', async () => {
      listKeys.mockResolvedValue({ items: [
        { ...createApiKey(), group_id: 2, routing: { mode: 'manual', group_ids: [2, 1] } },
        { ...createApiKey(), id: 2, group_id: 1, group: availableGroups[0] },
      ], total: 2 })
      const wrapper = await mountView()
      const [manual, single] = wrapper.findAll('[data-test="group-cell"] button')
      await single.trigger('click')
      expect(wrapper.find('input[placeholder="keys.searchGroup"]').exists()).toBe(true)
      expect(wrapper.find('#key-form').exists()).toBe(false)
      await single.trigger('click')
      await manual.trigger('click')
      expect(wrapper.find('input[placeholder="keys.searchGroup"]').exists()).toBe(false)
      expect(wrapper.findAll('[data-route-id]').map(el => el.attributes('data-route-id'))).toEqual(['2', '1'])
      expect(updateKey).not.toHaveBeenCalled()
    })

    it('编辑回显原有智能筛选并更新偏好', async () => {
      const routing = { mode: 'smart', preference: 'fast', required_models: ['a'], excluded_group_ids: [3], min_rate: 0, max_rate: 2, fallback_group_id: 2 }
      listKeys.mockResolvedValue({ items: [{ ...createApiKey(), group_id: 1, routing }], total: 1 })
      const wrapper = await mountView()
      await getButtonByText(wrapper, 'common.edit').trigger('click')
      expect(wrapper.get('[data-pref="fast"]').attributes('aria-pressed')).toBe('true')
      expect(wrapper.get('details').attributes('open')).toBeDefined()
      await wrapper.get('[data-pref="economy"]').trigger('click')
      await wrapper.get('#key-form').trigger('submit')
      expect(updateKey.mock.calls[0][1].routing).toEqual({ ...routing, preference: 'economy', cross_model_fallback: false })
    })

    it.each([
      { mode: 'manual', group_ids: [2, 1] },
      { mode: 'smart', preference: 'fast', required_models: ['a', 'b'], excluded_group_ids: [], min_rate: 0 },
    ])('$mode 历史路由经用户升级后才启用跨平台兜底', async policy => {
      const routing = { ...policy, cross_model_fallback: false }
      listKeys.mockResolvedValue({ items: [{ ...createApiKey(), group_id: 2, routing }], total: 1 })
      const wrapper = await mountView()
      const badge = wrapper.get('[data-test="group-cell"] button')
      expect(badge.text()).not.toContain('keys.route.crossModelFallback')
      await badge.trigger('click')
      expect(wrapper.text()).toContain('keys.route.legacyHint')
      await wrapper.get('[data-test="upgrade-routing"]').trigger('click')
      expect(wrapper.find('[data-tour="route-cross-model"] [role="switch"]').exists()).toBe(false)
      expect(wrapper.get('[data-tour="route-cross-model"]').text()).not.toContain('keys.route.alwaysOn')
      if (policy.mode === 'smart') expect(wrapper.get('label[for="route-models"]').text()).toBe('keys.route.modelAllowlist')
      await wrapper.get('#key-form').trigger('submit')
      expect(updateKey.mock.calls[0][1].routing).toEqual({ ...policy, cross_model_fallback: true })
    })

    it('智能跨平台兜底默认开启，可跨组选择白名单，预览与创建使用同一策略', async () => {
      vi.mocked(keysAPI.previewRouting).mockResolvedValue({
        group_ids: [1, 2], models: ['a', 'b'], models_by_group: { 1: ['a'], 2: ['b'] },
      })
      const wrapper = await openCreate(false)
      expect(wrapper.find('[data-tour="route-cross-model"] [role="switch"]').exists()).toBe(false)
      expect(wrapper.get('[data-tour="route-cross-model"]').text()).not.toContain('keys.route.alwaysOn')
      await vi.waitFor(() => expect(wrapper.text()).toContain('Shared group 1'))
      expect(wrapper.get('label[for="route-models"]').text()).toBe('keys.route.modelAllowlist')
      expect(wrapper.text()).toContain('keys.route.crossModelLimits')
      const models = wrapper.findComponent('#route-models')
      expect(models.props('options').filter((o: { disabled?: boolean }) => !o.disabled).map((o: { value: string }) => o.value)).toEqual(['a', 'b'])
      models.vm.$emit('update:modelValue', ['a', 'b'])
      await vi.waitFor(() => expect(keysAPI.previewRouting).toHaveBeenLastCalledWith(
        expect.objectContaining({ mode: 'smart', cross_model_fallback: true, required_models: ['a', 'b'] }), expect.any(AbortSignal)
      ))
      vi.mocked(keysAPI.create).mockResolvedValue(createApiKey())
      await wrapper.get('#key-form').trigger('submit')
      expect(vi.mocked(keysAPI.create).mock.calls[0][8]).toEqual(vi.mocked(keysAPI.previewRouting).mock.lastCall?.[0])
    })

    it('手动模式默认开启跨平台兜底，只提交有序分组，不携带智能筛选', async () => {
      const wrapper = await openCreate(false)
      wrapper.findComponent('#route-models').vm.$emit('update:modelValue', ['a'])
      await wrapper.get('[data-tour="route-manual"]').trigger('click')
      await groupSelect(wrapper).vm.$emit('update:modelValue', 2)
      await groupSelect(wrapper).vm.$emit('update:modelValue', 1)
      vi.mocked(keysAPI.create).mockResolvedValue(createApiKey())
      await wrapper.get('#key-form').trigger('submit')
      expect(vi.mocked(keysAPI.create).mock.calls[0][8]).toEqual({ mode: 'manual', group_ids: [2, 1], cross_model_fallback: true })
    })

    it.each([true, false])('引导只定位新密钥行的复制和使用按钮，当前页包含新密钥：%s', async (included) => {
      if (!included) localStorage.setItem('api-key-hidden-columns', '["key"]')
      const wrapper = await openCreate(false)
      const savedColumns = localStorage.getItem('api-key-hidden-columns')
      expect(wrapper.find('[data-tour="copy-key"]').exists()).toBe(false)
      isCurrentStep.mockReturnValue(true)
      const created = { ...createApiKey(), id: 33, name: 'Guide key', key: 'guide-example' }
      vi.mocked(keysAPI.create).mockRejectedValueOnce(new Error('failed')).mockResolvedValueOnce(created)
      await wrapper.get('#key-form').trigger('submit')
      await flushPromises()
      expect(nextStep).not.toHaveBeenCalled()
      listKeys.mockResolvedValueOnce({ items: included ? [createApiKey(), created] : [createApiKey()], total: 2 })
      await wrapper.get('#key-form').trigger('submit')
      await flushPromises()
      expect(nextStep).toHaveBeenCalledOnce()
      expect(wrapper.findAll('[data-row-id="33"]')).toHaveLength(1)
      const row = wrapper.get('[data-row-id="33"]')
      expect(wrapper.findAll('[data-tour="copy-key"], [data-tour="use-key"]')).toHaveLength(2)
      await row.get('[data-test="key-cell"] button[data-tour="copy-key"]').trigger('click')
      expect(copyToClipboard).toHaveBeenCalledWith(created.key, 'keys.copied')
      await row.get('[data-test="row-actions"] button[data-tour="use-key"]').trigger('click')
      expect(wrapper.findComponent({ name: 'UseKeyModal' }).props('apiKey')).toBe(created.key)
      expect(localStorage.getItem('api-key-hidden-columns')).toBe(savedColumns)
    })

    it('不接受任意外部回跳地址，也不自动弹出创建窗口', async () => {
      const wrapper = await mountView('/keys?returnTo=https://outside.example&tab=image')
      expect(wrapper.find('#key-form').exists()).toBe(false)
      await wrapper.get('[data-tour="keys-create-btn"]').trigger('click')
      await wrapper.get('[data-tour="key-form-name"]').setValue('Safe key')
      vi.mocked(keysAPI.create).mockResolvedValue(createApiKey())
      await wrapper.get('#key-form').trigger('submit')
      await flushPromises()
      expect(wrapper.vm.$router.currentRoute.value.path).toBe('/keys')
    })

    it('重新打开弹窗刷新分组和个人倍率，手动选择列出全部五个同平台组', async () => {
      const wrapper = await openCreate()
      await wrapper.get('[data-test="close-dialog"]').trigger('click')
      const fresh = [31, 32, 33, 34, 35].map(id => ({ ...availableGroups[4], id, name: `DS ${id}` }))
      getAvailableGroups.mockResolvedValue([availableGroups[1], ...fresh])
      getUserGroupRates.mockResolvedValue({ 31: 0.12 })
      await wrapper.get('[data-tour="keys-create-btn"]').trigger('click')
      await flushPromises()
      await wrapper.get('[data-tour="route-manual"]').trigger('click')
      await chooseProvider(wrapper, 'deepseek')
      expect(optionIds(wrapper)).toEqual([31, 32, 33, 34, 35])
      expect(groupSelect(wrapper).props('options')[0].label).toBe('DS 31 · 0.12×')
    })

    it('智能推荐可以展开全部匹配组，过滤无权限组并在切换平台后收起', async () => {
      const fresh = [31, 32, 33, 34, 35].map(id => ({ ...availableGroups[4], id, name: `DS ${id}` }))
      getAvailableGroups.mockResolvedValue([availableGroups[1], ...fresh])
      vi.mocked(keysAPI.previewRouting).mockResolvedValue({ group_ids: [99, 31, 32, 33, 34, 35, 2], models: [] })
      const wrapper = await openCreate(false)
      await chooseProvider(wrapper, 'deepseek')
      const rows = () => wrapper.findAll('[data-tour="key-form-group"] ol li').map(row => row.text())
      await vi.waitFor(() => expect(rows()).toHaveLength(3))
      await wrapper.get('[data-test="toggle-recommendations"]').trigger('click')
      expect(rows()).toHaveLength(5)
      expect(rows()[4]).toContain('DS 35')
      await chooseProvider(wrapper, 'openai')
      await vi.waitFor(() => expect(rows()).toHaveLength(3))
    })

    it('所有平台独立显示，支持分别多选且不影响列表筛选', async () => {
      const wrapper = await openCreate()
      const cards = wrapper.findAll('input[name="key-provider"]')
      expect(cards.map(card => card.attributes('value')).sort()).toEqual([...platforms].sort())
      expect(optionIds(wrapper)).toHaveLength(platforms.length)
      await chooseProvider(wrapper, 'openai')
      expect(optionIds(wrapper)).toEqual([2])
      await chooseProvider(wrapper, 'deepseek')
      expect(optionIds(wrapper)).toEqual([2, 5])
      await chooseProvider(wrapper, 'openai')
      expect(optionIds(wrapper)).toEqual([5])
      await chooseProvider(wrapper, 'deepseek')
      expect(optionIds(wrapper)).toHaveLength(platforms.length)
      for (const [index, platform] of platforms.entries()) {
        await chooseProvider(wrapper, platform)
        expect(optionIds(wrapper)).toEqual([index + 1])
        await chooseProvider(wrapper, platform)
      }
      expect(wrapper.findAllComponents({ name: 'Select' })[0].props('options')).toHaveLength(platforms.length + 2)
    })

    it.each([false, true])('兜底说明位于路由内容之后，不作为独立设置卡片，手动模式：%s', async manual => {
      const wrapper = await openCreate(manual)
      const section = wrapper.get('[data-tour="key-form-group"]')
      const note = wrapper.get('[data-tour="route-cross-model"]')
      expect(section.element.lastElementChild).toBe(note.element)
      expect(note.element.tagName).toBe('ASIDE')
      expect(note.find('[role="switch"]').exists()).toBe(false)
      expect(note.text()).toContain(manual ? 'keys.route.manualCrossModelHint' : 'keys.route.crossModelHint')
      expect(note.get('details summary').text()).toContain('keys.route.crossModelDetails')
    })

    it.each(['deepseek', 'zhipu', 'kimi', 'minimax', 'grok', 'gemini'])('智能模式预览与创建均保存独立的 %s 平台', async platform => {
      const id = platforms.indexOf(platform) + 1
      vi.mocked(keysAPI.previewRouting).mockResolvedValue({ group_ids: [id], models: [] })
      const wrapper = await openCreate(false)
      await chooseProvider(wrapper, platform)
      await vi.waitFor(() => expect(keysAPI.previewRouting).toHaveBeenLastCalledWith(
        expect.objectContaining({ providers: [platform] }), expect.any(AbortSignal)
      ))
      vi.mocked(keysAPI.create).mockResolvedValue(createApiKey())
      await wrapper.get('#key-form').trigger('submit')
      expect(vi.mocked(keysAPI.create).mock.calls[0][8]).toMatchObject({ providers: [platform] })
    })

    it.each([
      ['domestic', ['kimi', 'zhipu', 'deepseek', 'minimax'], [3, 4, 5, 6]],
      ['other', ['gemini', 'grok', 'antigravity', 'composite', 'opencode_go', 'typesafe', 'command_code', 'cline', 'ollama_cloud'], [7, 8, 9, 10, 11, 12, 13, 14, 15]],
    ] as const)('旧 %s 筛选回显为独立平台，只改名称不重写路由', async (provider, expected, ids) => {
      const routing = { mode: 'smart', preference: 'balanced', providers: [provider], cross_model_fallback: true }
      listKeys.mockResolvedValue({ items: [{ ...createApiKey(), group_id: ids[0], routing }], total: 1 })
      const wrapper = await mountView()
      await getButtonByText(wrapper, 'common.edit').trigger('click')
      const checked = wrapper.findAll<HTMLInputElement>('input[name="key-provider"]').filter(input => input.element.checked)
      expect(checked.map(input => input.element.value).sort()).toEqual([...expected].sort())
      await wrapper.get('[data-tour="route-manual"]').trigger('click')
      expect(optionIds(wrapper)).toEqual(ids.filter(id => id !== ids[0]))
      await wrapper.get('[data-tour="route-smart"]').trigger('click')
      await wrapper.get('[data-tour="key-form-name"]').setValue('Renamed')
      await wrapper.get('#key-form').trigger('submit')
      expect(updateKey.mock.calls[0][1]).not.toHaveProperty('routing')
    })

    it.each(['economy', 'balanced', 'fast'])('默认均衡，智能 %s 不要求手动分组', async preference => {
      const wrapper = await openCreate(false)
      expect(wrapper.get('[data-pref="balanced"]').attributes('aria-pressed')).toBe('true')
      expect(wrapper.find('[data-test="add-route"]').exists()).toBe(false)
      await wrapper.get(`[data-pref="${preference}"]`).trigger('click')
      await wrapper.get('[data-tour="key-form-name"]').setValue('Smart')
      vi.mocked(keysAPI.create).mockResolvedValue(createApiKey())
      await wrapper.get('#key-form').trigger('submit')
      await flushPromises()
      const args = vi.mocked(keysAPI.create).mock.calls[0]
      expect(args[1]).toBeUndefined()
      expect(args[8]).toMatchObject({ mode: 'smart', preference, cross_model_fallback: true })
    })

    it('跨平台保留添加顺序、阻止重复、支持键盘排序和删除', async () => {
      const wrapper = await openCreate()
      await wrapper.get('[data-tour="key-form-name"]').setValue('My key')
      await wrapper.get('#key-form').trigger('submit')
      expect(keysAPI.create).not.toHaveBeenCalled()
      expect(showError).toHaveBeenCalledWith('keys.groupRequired')
      await groupSelect(wrapper).vm.$emit('update:modelValue', 1)
      expect(optionIds(wrapper)).not.toContain(1)
      await chooseProvider(wrapper, 'deepseek')
      await chooseProvider(wrapper, 'zhipu')
      await groupSelect(wrapper).vm.$emit('update:modelValue', 5)
      await groupSelect(wrapper).vm.$emit('update:modelValue', 4)
      const order = () => wrapper.findAll('[data-route-id]').map(row => row.attributes('data-route-id'))
      expect(order()).toEqual(['1', '5', '4'])
      await wrapper.get('[data-route-id="5"] .route-handle').trigger('keydown', { key: 'ArrowUp' })
      expect(order()).toEqual(['5', '1', '4'])
      await wrapper.get('[data-route-id="4"] button:last-child').trigger('click')
      await wrapper.get('[data-tour="route-smart"]').trigger('click')
      await wrapper.get('[data-tour="route-manual"]').trigger('click')
      expect(order()).toEqual(['5', '1'])
      vi.mocked(keysAPI.create).mockResolvedValue({ ...createApiKey(), group_id: 5 })
      await wrapper.get('#key-form').trigger('submit')
      await flushPromises()
      const args = vi.mocked(keysAPI.create).mock.calls[0]
      expect(args.slice(0, 2)).toEqual(['My key', 5])
      expect(args[8]).toEqual({ mode: 'manual', group_ids: [5, 1], cross_model_fallback: true })
    })

    it('智能筛选保留零倍率、校验范围并阻止兜底与黑名单重叠', async () => {
      const wrapper = await openCreate(false)
      const choose = async (id: string, value: unknown) => {
        wrapper.findComponent(`#route-${id}`).vm.$emit('update:modelValue', value)
        await nextTick()
      }
      await choose('models', ['a', 'b'])
      await choose('fallback', 2)
      await choose('excluded', [2, 3])
      expect(wrapper.findComponent('#route-fallback').props('modelValue')).toBeNull()
      await choose('fallback', 4)
      await wrapper.get('[data-rate="min"]').setValue('2')
      await wrapper.get('[data-rate="max"]').setValue('1')
      await wrapper.get('#key-form').trigger('submit')
      expect(showError).toHaveBeenCalledWith('keys.route.rangeError')
      expect(keysAPI.create).not.toHaveBeenCalled()
      await wrapper.get('[data-rate="min"]').setValue('0')
      vi.mocked(keysAPI.create).mockResolvedValue(createApiKey())
      await wrapper.get('#key-form').trigger('submit')
      await flushPromises()
      expect(vi.mocked(keysAPI.create).mock.calls[0][8]).toEqual({mode: 'smart', preference: 'balanced', cross_model_fallback: true, required_models: ['a','b'], excluded_group_ids: [2,3], min_rate: 0, max_rate: 1, fallback_group_id: 4})
    })

    it('没有匹配时保留模型选项，允许重新筛选', async () => {
      const wrapper = await openCreate(false)
      await vi.waitFor(() => expect(wrapper.text()).toContain('Shared group 1'))
      vi.mocked(keysAPI.previewRouting).mockResolvedValue({group_ids: [], models: ['a', 'b']})
      await wrapper.get('[data-rate="max"]').setValue('0')
      await vi.waitFor(() => expect(wrapper.text()).toContain('keys.route.empty'))
      expect(wrapper.findComponent('#route-models').props('options')).toHaveLength(2)
      await wrapper.get('#key-form').trigger('submit')
      expect(keysAPI.create).not.toHaveBeenCalled()
    })

    it('平台筛选作用于目录、黑名单、兜底和推荐，隐藏无权限分组并保存选择', async () => {
      vi.mocked(keysAPI.previewRouting).mockResolvedValue({
        group_ids: [99, 2, 1], models: [], directory_only: true,
        models_by_group: {1: ['claude-sonnet-6.5', 'opus-5.5', 'claude-opus-6-5'], 2: ['gpt-6.2-sol', 'gpt-6.3-astra', 'gpt-6.2-astra'], 99: ['private']}
      })
      const wrapper = await openCreate(false)
      const select = (name: string) => wrapper.findComponent(`#route-${name}`)
      const values = (name: string) => select(name).props('options').map((o: {value: string}) => o.value)
      expect(wrapper.get<HTMLInputElement>('[data-rate="min"]').element.value).toBe('0')
      expect(wrapper.get<HTMLInputElement>('[data-rate="max"]').element.value).toBe('')
      await vi.waitFor(() => expect(wrapper.text()).toContain('keys.route.directoryOnly'))
      expect(values('models')).toEqual([-1, 'claude-opus-6-5', 'claude-sonnet-6.5', 'opus-5.5', -2, 'gpt-6.3-astra','gpt-6.2-astra','gpt-6.2-sol'])
      select('models').vm.$emit('update:modelValue', ['opus-5.5'])
      select('excluded').vm.$emit('update:modelValue', [3])
      select('fallback').vm.$emit('update:modelValue', 1)
      await chooseProvider(wrapper, 'openai')
      expect(values('excluded')).toEqual([2])
      expect(values('fallback')).toEqual([2])
      await vi.waitFor(() => expect(wrapper.text()).toContain('Shared group 2'))
      expect(wrapper.text()).not.toContain('Shared group 1')
      expect(values('models')).toEqual([-1, 'gpt-6.3-astra','gpt-6.2-astra','gpt-6.2-sol'])
      expect(keysAPI.previewRouting).toHaveBeenLastCalledWith(expect.objectContaining({providers:['openai'], required_models:[], excluded_group_ids:[], fallback_group_id:undefined}), expect.any(AbortSignal))
      await wrapper.get('[data-tour="route-manual"]').trigger('click')
      expect(optionIds(wrapper)).toEqual([2])
      await wrapper.get('[data-tour="route-smart"]').trigger('click')
      vi.mocked(keysAPI.create).mockResolvedValue(createApiKey())
      await wrapper.get('#key-form').trigger('submit')
      expect(vi.mocked(keysAPI.create).mock.calls[0][8]).toMatchObject({providers:['openai'], min_rate:0, max_rate:undefined})
    })

    it('默认全不选，禁用没有候选分组的平台', async () => {
      getAvailableGroups.mockResolvedValue([availableGroups[5]])
      const wrapper = await openCreate()
      expect(wrapper.get<HTMLInputElement>('input[value="minimax"]').element.checked).toBe(false)
      expect(wrapper.get<HTMLInputElement>('input[value="anthropic"]').element.disabled).toBe(true)
      expect(optionIds(wrapper)).toEqual([6])
    })

    it('shows the empty state when no groups are available', async () => {
      getAvailableGroups.mockResolvedValue([])
      const wrapper = await openCreate()
      expect(wrapper.get('[data-tour="key-form-provider"]').text()).toContain('common.noGroupsAvailable')
      expect(optionIds(wrapper)).toEqual([])
      expect(wrapper.findAll<HTMLInputElement>('input[name="key-provider"]').every((input) => input.element.disabled)).toBe(true)
    })

    it('延迟加载分组时保持不限制平台', async () => {
      let resolveGroups!: (value: typeof availableGroups) => void
      getAvailableGroups.mockReturnValue(new Promise((resolve) => { resolveGroups = resolve }))
      const wrapper = await openCreate()
      resolveGroups([availableGroups[1]])
      await flushPromises()
      expect(wrapper.get<HTMLInputElement>('input[value="openai"]').element.checked).toBe(false)
      expect(optionIds(wrapper)).toEqual([2])
    })

    it('resets provider and group when reopening create, and preserves edit options', async () => {
      const wrapper = await openCreate()
      await chooseProvider(wrapper, 'deepseek')
      await groupSelect(wrapper).vm.$emit('update:modelValue', 5)
      await wrapper.get('[data-test="close-dialog"]').trigger('click')
      await wrapper.get('[data-tour="keys-create-btn"]').trigger('click')
      await wrapper.get('[data-tour="route-manual"]').trigger('click')
      expect(optionIds(wrapper)).toHaveLength(platforms.length)
      expect(groupSelect(wrapper).props('modelValue')).toBeNull()
      await wrapper.get('[data-test="close-dialog"]').trigger('click')
      await getButtonByText(wrapper, 'common.edit').trigger('click')
      expect(wrapper.find('[data-tour="key-form-provider"]').exists()).toBe(true)
      expect(optionIds(wrapper)).toHaveLength(platforms.length)
    })
  })

  describe('usage stats loading', () => {
    it('renders the key list without waiting for slow usage stats', async () => {
      let resolveUsage!: (value: { stats: Record<string, unknown> }) => void
      getDashboardApiKeysUsage.mockReturnValue(new Promise((resolve) => { resolveUsage = resolve }))
      const wrapper = await mountView()

      const table = wrapper.findComponent({ name: 'DataTable' })
      expect(table.props('loading')).toBe(false)
      expect(table.props('data')).toHaveLength(1)
      expect(wrapper.find('[data-test="usage-pending"]').exists()).toBe(true)

      resolveUsage({
        stats: { 1: { api_key_id: 1, today_actual_cost: 0.5, total_actual_cost: 12.25 } },
      })
      await flushPromises()
      expect(wrapper.find('[data-test="usage-pending"]').exists()).toBe(false)
      expect(wrapper.get('[data-test="usage"]').text()).toContain('$12.2500')
    })

    it('stops showing usage placeholders when the usage request fails', async () => {
      const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
      getDashboardApiKeysUsage.mockRejectedValue(new Error('timeout'))
      const wrapper = await mountView()

      expect(wrapper.find('[data-test="usage-pending"]').exists()).toBe(false)
      const usage = () => wrapper.get('[data-test="usage"]').text()
      expect(usage()).not.toContain('$')
      expect(usage()).toContain('—')

      getDashboardApiKeysUsage.mockResolvedValueOnce({
        stats: { 1: { api_key_id: 1, today_actual_cost: 0, total_actual_cost: 12 } },
      })
      await wrapper.get('button[title="Refresh"]').trigger('click')
      await flushPromises()
      expect(usage()).toContain('$0.0000')
      expect(usage()).toContain('$12.0000')

      await wrapper.get('button[title="Refresh"]').trigger('click')
      await flushPromises()
      expect(usage()).not.toContain('$')
      consoleError.mockRestore()
    })
  })
})
