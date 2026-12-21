import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import OpsFailoverDiagnostics from '../OpsFailoverDiagnostics.vue'
import OpsErrorDetailModal from '../OpsErrorDetailModal.vue'

const api = vi.hoisted(() => ({
  getRequestErrorDetail: vi.fn(),
  getUpstreamErrorDetail: vi.fn(),
  listRequestErrorUpstreamErrors: vi.fn()
}))
vi.mock('@/api/admin/ops', () => ({ opsAPI: api }))
vi.mock('@/stores', () => ({ useAppStore: () => ({ showError: vi.fn() }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: vi.fn() }) }))
vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return { ...actual, useI18n: () => ({ t: (key: string, params?: { index?: number }) => params?.index ? `${key} ${params.index}` : key }) }
})

const toggle = (key: string) => `[data-testid="failover-diagnostics-toggle-${key}"]`
const render = (failoverDiagnostics?: string) => mount(OpsFailoverDiagnostics, {
  props: { failoverDiagnostics }, global: { stubs: { Icon: true } }
})

describe('OpsFailoverDiagnostics', () => {
  it('shows matching evidence and distinguishes unchanged credentials from an unknown comparison', () => {
    const wrapper = render(JSON.stringify({
      request: { history: { scanned: 60, paired: 7, unmatched_results: 2, pending_calls: 1 } },
      attempts: [{ history_changed: [0, 22], transport_state: { auth_present: true, auth_changed: false, turn_changed: true } }]
    }))
    for (const value of ['scanned: 60', 'paired: 7', 'unmatched: 2', 'pending: 1', 'changedItems: 0, 22', 'authChanged: common.no', 'turnChanged: common.yes']) {
      expect(wrapper.text()).toContain(value)
    }
    expect(wrapper.get(toggle('request')).text()).not.toContain('authChanged')
  })

  it.each([undefined, '', '  ', '{}', 'null'])('distinguishes missing diagnostics (%s) from zero attempts', raw => {
    const wrapper = render(raw)
    expect(wrapper.text()).toContain('failoverDiagnostics.noData')
    expect(wrapper.find('button').exists()).toBe(false)
  })

  it('keeps captured data lazy and separates request, outbound changes and final stream outcome', async () => {
    const wrapper = render(JSON.stringify({
      schema_version: 1,
      request: {
        model: 'example', tools: [{ name: 'lookup' }],
        input: [{ role: 'user', content: 'private prompt' }, { type: 'function_call', arguments: 'args' },
          { type: 'function_call_output', output: '<img src=x onerror=alert(1)>' }]
      },
      attempts: [
        { account_id: 7, account_name: 'relay-a', http_status: 502 },
        { account_id: 7, action: 'same_account_retry' },
        { account_id: 8, action: 'switch_account', http_status: 200, changed_paths: ['previous_response_id'], outbound: { model: 'mapped' } }
      ],
      outcome: { status: 400, stop_reason: 'not_retryable', real_output: false, message: 'invalid_prompt' },
      extension: 'future-value'
    }))
    for (const value of ['example', 'relay-a', '#8', '502', '200', '400', 'not_retryable', 'common.no',
      'failoverDiagnostics.retry', 'failoverDiagnostics.switch', 'previous_response_id', 'failoverDiagnostics.calls', 'failoverDiagnostics.results']) {
      expect(wrapper.text()).toContain(value)
    }
    expect(wrapper.find('pre').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('private prompt')
    await wrapper.get(toggle('request')).trigger('click')
    for (const value of ['private prompt', 'lookup', 'args', '<img src=x']) expect(wrapper.text()).toContain(value)
    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('mapped')
    await wrapper.get(toggle('attempt-2')).trigger('click')
    expect(wrapper.text()).toContain('"model": "mapped"')
    await wrapper.get(toggle('outcome')).trigger('click')
    expect(wrapper.text()).toContain('invalid_prompt')
    expect(wrapper.text()).not.toContain('future-value')
    await wrapper.get(toggle('full')).trigger('click')
    expect(wrapper.text()).toContain('future-value')
  })

  it('uses captured counts rather than recounting the truncated body of each snapshot', async () => {
    const wrapper = render(JSON.stringify({
      request: {
        context: 50, tool_count: 6, encrypted_count: 1, reference_count: 3,
        item_types: { function_call: 3, custom_tool_call: 2, function_call_output: 2, tool_search_output: 1 },
        truncated: true, body: { input: [{ type: 'function_call_output', output: 'tail' }] }
      },
      attempts: [{ sequence: 1, context: 45, tool_count: 4, body: { instructions: 'outbound-only' } }]
    }))
    expect(wrapper.text()).toContain('failoverDiagnostics.truncated')
    const request = wrapper.get(toggle('request')).text()
    for (const value of ['inputs: 50', 'tools: 6', 'calls: 5', 'results: 3', 'encrypted: 1', 'references: 3']) {
      expect(request).toContain(value)
    }
    expect(wrapper.get(toggle('attempt-0')).text()).toContain('inputs: 45')
    await wrapper.get(toggle('attempt-0')).trigger('click')
    expect(wrapper.text()).toContain('outbound-only')
    expect(wrapper.text()).not.toContain('tail"')
  })

  it('preserves gaps in sequence numbers and distinguishes HTTP acceptance from a stream error', () => {
    const wrapper = render(JSON.stringify({
      attempts: [
        { sequence: 1, action: 'initial', http_status: 502 },
        { sequence: 12, action: 'switch_account', http_status: 200, status: 400, reason: 'stream_failed', real_output: false,
          error: { code: 'invalid_prompt', param: 'input[2].call_id' }, client_output_written: false, turn_state_isolated: true }
      ],
      outcome: { status: 400, attempt_count: 12 }
    }))
    expect(wrapper.text()).toContain('failoverDiagnostics.attempts: 2')
    expect(wrapper.text()).toContain('failoverDiagnostics.total: 12')
    expect(wrapper.text()).toContain('failoverDiagnostics.truncated')
    const last = wrapper.get(toggle('attempt-1')).text()
    for (const text of ['attempt 12', 'HTTP 200', 'status: 400', 'stream_failed', 'common.no', 'invalid_prompt',
      'input[2].call_id', 'failoverDiagnostics.written', 'failoverDiagnostics.isolated']) {
      expect(last).toContain(text)
    }
  })

  it('falls back to escaped text for malformed JSON', async () => {
    const wrapper = render('{<script>broken</script>')
    expect(wrapper.text()).toContain('failoverDiagnostics.invalid')
    expect(wrapper.text()).not.toContain('broken')
    await wrapper.get(toggle('raw')).trigger('click')
    expect(wrapper.get('pre').text()).toContain('<script>broken</script>')
    expect(wrapper.find('script').exists()).toBe(false)
  })

  it('distinguishes capture truncation from pagination and resets all panels on prop changes', async () => {
    const wrapper = render(JSON.stringify({ request: { input: 'a'.repeat(12000) + 'last-part' }, truncated: true }))
    expect(wrapper.text()).toContain('failoverDiagnostics.truncated')
    expect(wrapper.text().length).toBeLessThan(1000)
    await wrapper.get(toggle('request')).trigger('click')
    expect(wrapper.text()).not.toContain('last-part')
    await wrapper.get('[data-testid="diagnostics-more"]').trigger('click')
    expect(wrapper.text()).toContain('last-part')
    await wrapper.get(toggle('full')).trigger('click')
    await wrapper.setProps({ failoverDiagnostics: JSON.stringify({ request: { input: 'new-content' } }) })
    expect(wrapper.find('pre').exists()).toBe(false)
    expect(wrapper.text()).not.toMatch(/last-part|new-content|failoverDiagnostics.truncated/)
    await wrapper.get(toggle('request')).trigger('click')
    expect(wrapper.text()).toContain('new-content')
    await wrapper.setProps({ failoverDiagnostics: undefined })
    expect(wrapper.text()).not.toContain('new-content')
  })

  it('ignores late details and linked errors after switching records or error type', async () => {
    let finishOld!: (data: unknown) => void
    let finishLinked!: (data: unknown) => void
    api.getRequestErrorDetail.mockReturnValueOnce(new Promise(resolve => { finishOld = resolve }))
      .mockResolvedValueOnce({ id: 2, failover_diagnostics: '{"request":{"model":"current"}}' })
    api.listRequestErrorUpstreamErrors.mockReturnValueOnce(new Promise(resolve => { finishLinked = resolve }))
      .mockResolvedValueOnce({ items: [] })
    api.getUpstreamErrorDetail.mockResolvedValueOnce({ id: 2 })
    const wrapper = mount(OpsErrorDetailModal, {
      props: { show: true, errorId: 1, errorType: 'request' },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } }
    })
    await wrapper.setProps({ errorId: 2 })
    await flushPromises()
    finishOld({ id: 1, failover_diagnostics: '{"request":{"model":"stale"}}' })
    finishLinked({ items: [{ id: 1, message: 'stale-linked' }] })
    await flushPromises()
    expect(wrapper.text()).toContain('current')
    expect(wrapper.text()).not.toContain('stale')
    await wrapper.setProps({ errorType: 'upstream' })
    await flushPromises()
    expect(wrapper.text()).not.toContain('current')
    expect(wrapper.text()).toContain('failoverDiagnostics.noData')
    await wrapper.setProps({ show: false })
    expect(wrapper.findComponent(OpsFailoverDiagnostics).exists()).toBe(false)
  })
})
