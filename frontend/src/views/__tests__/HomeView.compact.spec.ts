import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'

import HomeView from '../HomeView.vue'
import { getModelFactory } from '@/api/modelFactory'
import { listPublic } from '@/api/announcements'

vi.mock('@/api/modelFactory', () => ({ getModelFactory: vi.fn() }))
vi.mock('@/api/announcements', () => ({ listPublic: vi.fn() }))

const { appStore, authStore } = vi.hoisted(() => ({
  appStore: {
    cachedPublicSettings: {} as Record<string, unknown>,
    siteName: 'Fallback site',
    siteLogo: '',
    docUrl: '',
    publicSettingsLoaded: true,
    fetchPublicSettings: vi.fn(),
  },
  authStore: {
    isAuthenticated: false,
    isAdmin: false,
    user: null as { email?: string } | null,
    checkAuth: vi.fn(),
  },
}))

vi.mock('@/stores', () => ({
  useAppStore: () => appStore,
  useAuthStore: () => authStore,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => appStore,
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key }),
  }
})

function mountHome(settings: Record<string, unknown> = {}) {
  appStore.cachedPublicSettings = {
    site_name: 'Test site',
    site_subtitle: 'Test subtitle',
    ...settings,
  }

  return mount(HomeView, {
    global: {
      stubs: {
        RouterLink: RouterLinkStub,
        Teleport: true,
        LocaleSwitcher: { template: '<div data-testid="locale-switcher" />' },
        Icon: { template: '<span data-testid="icon" />' },
      },
    },
  })
}

function compactDestination(wrapper: ReturnType<typeof mountHome>) {
  return wrapper.get('[data-testid="compact-home"] main').findComponent(RouterLinkStub).props('to')
}

function modelPlazaDestination(wrapper: ReturnType<typeof mountHome>) {
  return wrapper
    .findAllComponents(RouterLinkStub)
    .find((link) => link.props('to') === '/model-factory')
    ?.props('to')
}

describe('HomeView compact mode', () => {
  beforeEach(() => {
    authStore.isAuthenticated = false
    authStore.isAdmin = false
    authStore.user = null
    authStore.checkAuth.mockClear()
    appStore.fetchPublicSettings.mockClear()
    vi.mocked(getModelFactory).mockReset().mockResolvedValue({ description: '', groups: [] })
    vi.mocked(listPublic).mockReset().mockResolvedValue([])
    localStorage.clear()
    vi.spyOn(window, 'matchMedia').mockReturnValue({ matches: false } as MediaQueryList)
  })

  it('renders custom HTML ahead of compact mode', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      home_content: '<section id="custom-home">Custom home</section>',
    })

    expect(wrapper.get('#custom-home').text()).toBe('Custom home')
    expect(wrapper.find('[data-testid="compact-home"]').exists()).toBe(false)
  })

  it('renders custom URL content ahead of compact mode', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      home_content: ' https://example.com/home ',
    })

    expect(wrapper.get('iframe').attributes('src')).toBe('https://example.com/home')
    expect(wrapper.find('[data-testid="compact-home"]').exists()).toBe(false)
  })

  it('treats whitespace-only custom content as empty and selects compact mode', () => {
    const wrapper = mountHome({ compact_home_enabled: true, home_content: ' \n\t ' })

    expect(wrapper.get('[data-testid="compact-home"]').text()).toContain('Test site')
  })

  it.each([undefined, false])('selects the default home when compact mode is %s', (enabled) => {
    const settings = enabled === undefined ? {} : { compact_home_enabled: enabled }
    const wrapper = mountHome(settings)

    expect(wrapper.find('[data-testid="compact-home"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="public-home"]').exists()).toBe(true)
  })

  it('links unauthenticated visitors to login', () => {
    expect(compactDestination(mountHome({ compact_home_enabled: true }))).toBe('/login')
  })

  it('links authenticated users to their dashboard', () => {
    authStore.isAuthenticated = true

    expect(compactDestination(mountHome({ compact_home_enabled: true }))).toBe('/dashboard')
  })

  it('links administrators to the admin dashboard', () => {
    authStore.isAuthenticated = true
    authStore.isAdmin = true

    const wrapper = mountHome({ compact_home_enabled: true })
    expect(compactDestination(wrapper)).toBe('/admin/dashboard')
    expect(authStore.checkAuth).toHaveBeenCalledOnce()
    expect(appStore.fetchPublicSettings).not.toHaveBeenCalled()
  })

  it('shows the model plaza link to anonymous visitors when public access is enabled', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      model_plaza_enabled: true,
      model_plaza_require_auth: false,
    })

    expect(modelPlazaDestination(wrapper)).toBe('/model-factory')
  })

  it('keeps the public catalog visible when the legacy plaza requires sign-in', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      model_plaza_enabled: true,
      model_plaza_require_auth: true,
    })

    expect(modelPlazaDestination(wrapper)).toBe('/model-factory')
  })

  it('shows the model plaza link to authenticated visitors when sign-in is required', () => {
    authStore.isAuthenticated = true

    const wrapper = mountHome({
      compact_home_enabled: true,
      model_plaza_enabled: true,
      model_plaza_require_auth: true,
    })

    expect(modelPlazaDestination(wrapper)).toBe('/model-factory')
  })

  it('shows the model plaza link in the default home header', () => {
    const wrapper = mountHome({
      model_plaza_enabled: true,
      model_plaza_require_auth: false,
    })

    expect(modelPlazaDestination(wrapper)).toBe('/model-factory')
    expect(wrapper.get('main').findAllComponents(RouterLinkStub).map(link => link.props('to')))
      .toContain('/model-factory')
  })

  it.each([
    { authenticated: false, admin: false, path: '/dashboard' },
    { authenticated: true, admin: false, path: '/dashboard' },
    { authenticated: true, admin: true, path: '/admin/dashboard' },
  ])('provides a hero dashboard link (authenticated: $authenticated, admin: $admin)', ({ authenticated, admin, path }) => {
    authStore.isAuthenticated = authenticated
    authStore.isAdmin = admin
    const wrapper = mountHome()
    const dashboard = wrapper.get('main').findAllComponents(RouterLinkStub)
      .find(link => link.text() === 'home.goToDashboard')

    expect(dashboard?.props('to')).toBe(path)
  })

  it.each([true, false])('honors registration settings in the default home header (%s)', (enabled) => {
    const wrapper = mountHome({ registration_enabled: enabled })
    const links = wrapper.get('header').findAllComponents(RouterLinkStub).map(link => link.props('to'))

    expect(links).toContain('/login')
    expect(links.includes('/register')).toBe(enabled)
  })

  it('shows guest prices, scheduling status, public announcements, and the configured manual', async () => {
    const data = { description: '', groups: [{
      id: 1, name: 'Public group', rate_multiplier: 0.5, platform: 'openai',
      image_rate_independent: true, image_rate_multiplier: 2,
      models: [
        {
          name: 'example-model', platform: 'openai', availability: 'schedulable',
          pricing: { billing_mode: 'token', input_price: 0.000002, output_price: 0.000008, intervals: null },
        },
        {
          name: 'example-image', platform: 'openai', availability: 'unavailable',
          pricing: { billing_mode: 'image', per_request_price: 0.02, intervals: null },
        },
        {
          name: 'example-free', platform: 'openai',
          pricing: { billing_mode: 'per_request', per_request_price: 0, intervals: null },
        },
        { name: 'example-unpriced', platform: 'openai', pricing: null },
      ],
    }] } as unknown as Awaited<ReturnType<typeof getModelFactory>>
    vi.mocked(getModelFactory).mockResolvedValue(data)
    vi.mocked(listPublic).mockResolvedValue([{
      id: 1, title: 'Public news', content: '**Details**\n\n<img src="/test.png" onerror="alert(1)">', published_at: '2026-12-08T01:00:00Z',
    }])
    const wrapper = mountHome({ doc_url: 'https://example.com/manual', api_base_url: 'https://api.example.com/v1' })
    await flushPromises()
    const models = wrapper.get('[data-testid="home-models"]')
    const billingNotice = models.get('[data-testid="model-billing-notice"]')
    expect(billingNotice.findAll('strong').map(item => item.text())).toEqual([
      'home.publicCatalog.billingNotice.cnyRule',
      'home.publicCatalog.billingNotice.details',
    ])
    expect(billingNotice.text()).toContain('home.publicCatalog.billingNotice.title')
    expect(billingNotice.text()).toContain('home.publicCatalog.billingNotice.comparison')
    const rows = models.findAll('tbody tr')
    expect(rows[0].text()).toContain('example-model')
    expect(rows[0].text()).toContain('$1')
    expect(rows[0].text()).toContain('$4')
    expect(rows[0].text()).toContain('home.publicCatalog.schedulable')
    expect(rows[1].text()).toContain('$0.04')
    expect(rows[1].text()).toContain('home.publicCatalog.unavailable')
    expect(rows[2].get('td:nth-child(2) .font-mono').text()).toBe('$0')
    expect(rows[2].text()).toContain('home.publicCatalog.unknown')
    expect(rows[3].text()).toContain('home.publicCatalog.noPrice')
    const news = wrapper.get('[data-testid="home-announcements"] li button')
    expect(news.text()).toContain('Public news')
    await news.trigger('click')
    expect(wrapper.get('[role="dialog"] .markdown-body strong').text()).toBe('Details')
    expect(wrapper.get('[role="dialog"] .markdown-body img').attributes('onerror')).toBeUndefined()
    await wrapper.get('[role="dialog"] .modal-header button').trigger('click')
    expect(wrapper.get('[data-testid="home-manual"]').attributes('href')).toBe('https://example.com/manual')
    expect(wrapper.get('#home-guide code').text()).toBe('https://api.example.com/v1')
    expect(wrapper.get('[data-testid="home-trial"]').text()).toContain('home.publicCatalog.trialNotice')
    await models.get('input').setValue('no matching model')
    expect(models.text()).not.toContain('example-model')
    wrapper.unmount()
  })

  it('highlights the section selected by each hero shortcut', async () => {
    const wrapper = mountHome()
    for (const id of ['home-models', 'home-announcements', 'home-guide']) {
      await wrapper.get(`a[href="#${id}"]`).trigger('click')
      expect(wrapper.get(`#${id}`).classes()).toContain('home-panel-highlight')
      expect(wrapper.findAll('.home-panel-highlight')).toHaveLength(1)
    }
    wrapper.unmount()
  })

  it('loads the full public announcement list on demand and returns to it from a detail', async () => {
    const item = { id: 6, title: 'Earlier public news', content: '**Earlier detail** [魔眼](/demos/magic-eye.html) $x^2$', published_at: '2026-12-08T01:00:00Z' }
    vi.mocked(listPublic).mockResolvedValueOnce([]).mockResolvedValueOnce([item])
    const wrapper = mountHome()
    await flushPromises()
    expect(listPublic).toHaveBeenCalledTimes(1)
    await wrapper.get('[data-testid="home-all-announcements"]').trigger('click')
    await flushPromises()
    expect(listPublic).toHaveBeenLastCalledWith(expect.objectContaining({ all: true }))
    await wrapper.get('[role="dialog"] li button').trigger('click')
    expect(wrapper.get('[role="dialog"] .markdown-body strong').text()).toBe('Earlier detail')
    expect(wrapper.find('[role="dialog"] .markdown-body .katex').exists()).toBe(true)
    expect(wrapper.get('[role="dialog"] .markdown-body a').attributes()).toMatchObject({ target: '_blank', rel: 'noopener noreferrer' })
    await wrapper.get('[data-testid="home-back-to-announcements"]').trigger('click')
    expect(wrapper.get('[role="dialog"] li button').text()).toContain('Earlier public news')
    wrapper.unmount()
  })

  it('distinguishes catalog and announcement failures from empty data', async () => {
    vi.mocked(getModelFactory).mockRejectedValue(new Error('unavailable'))
    vi.mocked(listPublic).mockRejectedValue(new Error('unavailable'))
    const wrapper = mountHome()
    await flushPromises()
    expect(wrapper.get('[data-testid="home-models"]').text()).toContain('modelPlaza.loadFailed')
    expect(wrapper.get('[data-testid="home-announcements"]').text()).toContain('home.publicCatalog.newsFailed')
  })

  it('keeps the public catalog visible when the legacy plaza is disabled', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      model_plaza_enabled: false,
      model_plaza_require_auth: false,
    })

    expect(modelPlazaDestination(wrapper)).toBe('/model-factory')
  })
})
