import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import BusinessHistoryView from '../BusinessHistoryView.vue'
import { ref } from 'vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import zhBusinessHistory from '@/i18n/locales/zh/admin/businessHistory'
import enBusinessHistory from '@/i18n/locales/en/admin/businessHistory'

const getBusinessSummary = vi.hoisted(() => vi.fn())
const getBusinessUserEntries = vi.hoisted(() => vi.fn())
const assets = vi.hoisted(() => vi.fn())
const rechargeSummary = vi.hoisted(() => vi.fn())
const refreshBusinessBalances = vi.hoisted(() => vi.fn())
const notifications = vi.hoisted(() => ({ showError: vi.fn() }))

vi.mock('@/api/admin', () => ({ adminAPI: { dashboard: { getBusinessSummary, getBusinessUserEntries }, accounts: { refreshBusinessBalances } } }))
vi.mock('@/api/admin/balanceCenter', () => ({ balanceCenterAPI: { assets, rechargeSummary } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => notifications }))
vi.mock('vue-i18n', async () => ({
  ...(await vi.importActual<typeof import('vue-i18n')>('vue-i18n')),
  useI18n: () => ({ t: (key: string) => key, locale: ref('zh') })
}))
vi.mock('vue-chartjs', () => ({
  Line: {
    name: 'Line',
    props: ['data', 'options'],
    template: '<div data-test="business-history-chart" />'
  }
}))

const response = {
  profit_history: [
    { bucket_date: '2026-08-16', cumulative_profit: 13081.93, daily_profit: null, captured_at: '2026-08-16T15:59:30Z', status: 'snapshot' },
    { bucket_date: '2026-08-17', cumulative_profit: 13581.93, daily_profit: 500, captured_at: '2026-08-17T02:00:00Z', status: 'current' },
    { bucket_date: '2026-07-08', cumulative_profit: 10, daily_profit: 1, captured_at: '2026-07-08T02:00:00Z', status: 'snapshot' }
  ],
  // 实账样例故意与请求估算不同，防止卡片退回估算口径。
  ledger: {
    cash_balance: 600, subscription_balance: 78.9, total_balance: 678.9,
    known_balance_subtotal: 678.9, unknown_sites: 0,
    lifetime_consumption_estimate: 8254.07, lifetime_profit_estimate: -8174.07,
    opening_balance: 600, closing_balance: 660.25,
    opening_captured_at: '2026-07-08T15:59:00Z', closing_captured_at: '2026-08-17T02:00:00Z',
    range_consumption: null, range_profit: null, range_status: 'inexact_boundary',
    range_consumption_estimate: 1174.31, range_profit_estimate: -1154.31
  },
  upstream_recharge_total: 8932.97,
  user_balance_total: 321.45,
  upstream_balance_total: 678.9,
  range_upstream_recharge_total: 1234.56,
  range_user_balance_total: 300.5,
  range_upstream_balance_total: 660.25,
  range_balance_snapshot_date: '2026-08-16T00:00:00Z',
  range_balance_captured_at: '2026-08-16T15:59:30Z',
  lifetime: {
    recharge_amount: 500,
    total_requests: 999,
    input_tokens: 1000,
    output_tokens: 200,
    cache_creation_tokens: 100,
    cache_read_tokens: 700,
    total_tokens: 2000,
    total_cost: 90,
    actual_cost: 80,
    actual_cost_excluding_admin: 70,
    account_cost: 60,
    account_cost_excluding_admin: 50,
    upstream_cost: 45,
    upstream_cost_excluding_admin: 40
  },
  range: {
    recharge_amount: 120,
    total_requests: 123,
    input_tokens: 1000,
    output_tokens: 200,
    cache_creation_tokens: 100,
    cache_read_tokens: 700,
    total_tokens: 2000,
    total_cost: 30,
    actual_cost: 20,
    actual_cost_excluding_admin: 18,
    account_cost: 10,
    account_cost_excluding_admin: 9,
    upstream_cost: 8,
    upstream_cost_excluding_admin: 7
  },
  daily: [
    { bucket_date: '2026-08-17T00:00:00Z', recharge_amount: 70, total_requests: 73, total_tokens: 1200, actual_cost: 12, actual_cost_excluding_admin: 11, account_cost: 7, account_cost_excluding_admin: 6, upstream_cost: 5, upstream_cost_excluding_admin: 4 },
    { bucket_date: '2026-08-16T00:00:00Z', recharge_amount: 50, total_requests: 50, total_tokens: 800, actual_cost: 8, actual_cost_excluding_admin: 7, account_cost: 3, account_cost_excluding_admin: 3, upstream_cost: 3, upstream_cost_excluding_admin: 3 }
  ]
}

const mountAllView = () => mount(BusinessHistoryView, {
  global: {
    stubs: {
      AppLayout: { template: '<div><slot /></div>' },
      Icon: true,
      LoadingSpinner: true,
      BaseDialog: { props: ['show', 'title'], template: '<div v-if="show" data-test="details-dialog"><h2>{{ title }}</h2><slot /></div>' }
    }
  }
})

const mountView = async () => {
  const wrapper = mountAllView()
  await flushPromises()
  return wrapper
}

async function editDates(wrapper: ReturnType<typeof mountAllView>, start: string, end?: string) {
  await wrapper.get('.date-picker-trigger').trigger('click')
  const inputs = wrapper.findAll('.date-picker-input')
  await inputs[0].setValue(start)
  if (end) await inputs[1].setValue(end)
}

async function applyDates(wrapper: ReturnType<typeof mountAllView>, start: string, end: string) {
  await editDates(wrapper, start, end)
  await wrapper.get('.date-picker-apply').trigger('click')
  await flushPromises()
}

async function mountRangeView() {
  const wrapper = await mountView()
  await applyDates(wrapper, '2026-08-01', '2026-08-17')
  return wrapper
}

describe('BusinessHistoryView', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-08-17T10:00:00+08:00'))
    getBusinessSummary.mockReset()
    getBusinessSummary.mockResolvedValue(response)
    notifications.showError.mockReset()
    assets.mockReset()
    rechargeSummary.mockReset()
    refreshBusinessBalances.mockReset()
    refreshBusinessBalances.mockResolvedValue({ total_balance: 328, failed_accounts: 0, sites: [{ domain: 'up.example', balance: 328, failed_accounts: 0 }], refreshed_at: '2026-08-17T02:00:00Z' })
  })

  afterEach(() => vi.useRealTimers())

  it('凭据失效提示不自动消失，重进仍显示，成功后清除', async () => {
    getBusinessSummary.mockResolvedValue({ ...response, withdrawal_sync_status: 'auth_failed' })
    const wrapper = await mountView()
    const selector = '[data-test="withdrawal-sync-message"]'
    expect(wrapper.get(selector).text()).toBe('admin.businessHistory.withdrawalSync.auth_failed')
    vi.advanceTimersByTime(60_000)
    expect(wrapper.find(selector).exists()).toBe(true)
    wrapper.unmount()
    const reopened = await mountView()
    expect(reopened.find(selector).exists()).toBe(true)
    getBusinessSummary.mockResolvedValue({ ...response, withdrawal_sync_status: 'ok' })
    await reopened.get('[data-test="history-all"]').trigger('click')
    await flushPromises()
    expect(reopened.find(selector).exists()).toBe(false)
    reopened.unmount()
  })

  it('默认恢复原日期范围并复用使用记录的日期控件', async () => {
    const wrapper = await mountView()
    expect(getBusinessSummary).toHaveBeenCalledWith({ start_date: '2026-07-09', end_date: '2026-08-17' })
    const picker = wrapper.getComponent(DateRangePicker)
    expect(picker.props('startDate')).toBe('2026-07-09')
    expect(picker.props('endDate')).toBe('2026-08-17')
    expect(wrapper.get('[data-test="applied-range"]').text()).toBe('2026-07-09 ～ 2026-08-17')
  })

  it('充值明细按选定日期读取，并单独标记已打款提现', async () => {
    getBusinessUserEntries.mockResolvedValue({ count: 1, total: 300, items: [{
      id: 13, email: 'external@example.net', username: '', source: 'merchant_withdrawal', occurred_at: '2026-08-17T09:00:00+08:00', amount: 300
    }] })
    const wrapper = await mountRangeView()
    await wrapper.get('[data-test="user-total-recharge"]').trigger('click')
    await flushPromises()
    expect(getBusinessUserEntries).toHaveBeenLastCalledWith('recharge', 1, { start_date: '2026-08-01', end_date: '2026-08-17' })
    expect(wrapper.get('[data-test="user-entry-row"]').text()).toContain('admin.businessHistory.merchantWithdrawal')
    expect(wrapper.get('[data-test="user-entry-row"]').text()).toContain('¥300.00')
    getBusinessUserEntries.mockResolvedValue({ count: 1, total: 90, items: [{ id: 1, email: 'customer@example.net', source: 'balance', occurred_at: null, amount: 90 }] })
    await wrapper.get('[data-test="user-balance-total"]').trigger('click')
    await flushPromises()
    expect(getBusinessUserEntries).toHaveBeenLastCalledWith('balance', 1, { start_date: '2026-08-01', end_date: '2026-08-17' })
    expect(wrapper.get('[data-test="user-entry-row"]').text()).toContain('¥90.00')
  })

  it('直接使用后端充值与余额，不按授信日期重复扣减', async () => {
    vi.setSystemTime(new Date('2026-11-09T10:00:00+08:00'))
    const targetDay = { ...response.daily[0], bucket_date: '2026-11-08', recharge_amount: 215.79 }
    getBusinessSummary.mockResolvedValue({ ...response, range: { ...response.range, recharge_amount: 215.79 }, daily: [targetDay] })
    const wrapper = await mountView()
    expect(wrapper.get('[data-test="user-total-recharge"]').text()).toBe('¥215.79')
    expect(wrapper.get('[data-test="user-balance-total"]').text()).toBe('¥321.45')
    await applyDates(wrapper, '2026-11-09', '2026-11-09')
    expect(wrapper.get('[data-test="user-balance-total"]').text()).toBe('¥321.45')
  })

  it('完整建站日期范围沿用全部历史口径，上游总消费按充值减当前余额计算', async () => {
    const wrapper = await mountView()
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥8,604.97')
    expect(wrapper.get('[data-test="user-total-recharge"]').text()).toBe('¥120.00')
    expect(wrapper.text()).toContain('admin.businessHistory.lifetimeUpstreamConsumption')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('¥-8,524.97')
    expect(wrapper.findAll('[data-test="history-cumulative-profit"]')[0].text()).toBe('¥-8,524.97')
    expect(wrapper.findAll('[data-test="history-cumulative-profit"]')[1].text()).toBe('¥13,081.93')
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).not.toBe('--')
  })

  it('7月9日以前开始且覆盖至今的查询视为全部历史', async () => {
    const wrapper = await mountView()
    await applyDates(wrapper, '2026-07-01', '2026-08-17')
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥8,604.97')
  })

  it('历史日期范围使用期初余额加区间充值减期末余额，不使用请求成本估算', async () => {
    const wrapper = await mountView()
    await applyDates(wrapper, '2026-07-09', '2026-08-10')
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥1,174.31')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('¥-1,154.31')
    expect(wrapper.text()).toContain('admin.businessHistory.upstreamTotalConsumptionFormula')
    expect(wrapper.get('[data-test="upstream-recharge-total"]').text()).toBe('¥1,234.56')
  })

  it('跨北京时间午夜刷新后，截止昨日的日期范围恢复历史区间算法', async () => {
    const wrapper = await mountView()
    vi.setSystemTime(new Date('2026-08-18T00:01:00+08:00'))
    await wrapper.get('[data-test="refresh-upstream-balance"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥1,174.31')
    expect(wrapper.get('[data-test="ledger-status"]').text()).toBe('admin.businessHistory.ledgerInexactBoundary')
  })

  it('日期快捷项仅在应用后查询，经营历史仍按整天核算', async () => {
    const wrapper = await mountView()
    getBusinessSummary.mockClear()
    await wrapper.get('.date-picker-trigger').trigger('click')
    expect(wrapper.findAll('.date-picker-preset').map(button => button.text())).not.toContain('dates.last24Hours')
    await wrapper.findAll('.date-picker-preset').find(button => button.text() === 'dates.lastMonth')!.trigger('click')
    expect(getBusinessSummary).not.toHaveBeenCalled()
    expect(wrapper.findAll('.date-picker-input')[0].attributes('type')).toBe('date')
    await wrapper.get('.date-picker-apply').trigger('click')
    await flushPromises()
    expect(getBusinessSummary).toHaveBeenCalledWith({ start_date: '2026-07-01', end_date: '2026-07-31' })
  })

  it('全部消费使用总充值减账号余额，刷新余额后消费收益同步变化', async () => {
    const wrapper = mountAllView()
    await flushPromises()
    await wrapper.get('[data-test="history-all"]').trigger('click')
    await flushPromises()
    expect(getBusinessSummary).toHaveBeenCalledWith()
    expect(refreshBusinessBalances).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-test="range-requests"]').text()).toBe('999')
    expect(wrapper.get('[data-test="upstream-balance-total"]').text()).toBe('¥328.00')
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥8,604.97')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('¥-8,524.97')
    // 当天累计值使用同一资产账本；历史快照不能被覆盖。
    expect(wrapper.findAll('[data-test="history-cumulative-profit"]')[0].text()).toBe('¥-8,524.97')
    expect(wrapper.findAll('[data-test="history-cumulative-profit"]')[1].text()).toBe('¥13,081.93')
    expect(wrapper.get('[data-test="history-total-cumulative"]').text()).toBe('¥-8,524.97')
    refreshBusinessBalances.mockResolvedValue({ total_balance: 300, failed_accounts: 0, sites: [], refreshed_at: '2026-08-17T02:01:00Z' })
    await wrapper.get('[data-test="refresh-upstream-balance"]').trigger('click')
    await flushPromises()
    expect(refreshBusinessBalances).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[data-test="upstream-balance-total"]').text()).toBe('¥300.00')
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥8,632.97')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('¥-8,552.97')
  })

  it('列表末尾汇总每日数值，累计收益只取最后一天而不重复求和', async () => {
    const wrapper = await mountRangeView()
    const total = wrapper.get('[data-test="history-total-row"]')
    expect(total.text()).toContain('123')
    expect(total.text()).toContain('¥20.00')
    expect(total.findAll('td')[7].text()).toBe('--')
    expect(total.get('[data-test="history-total-cumulative"]').text()).toBe('¥13,581.93')
  })

  it('账号余额失败按零汇总，卡片与明细正常展示且不影响历史核算', async () => {
    refreshBusinessBalances.mockResolvedValue({ total_balance: 18, failed_accounts: 1, sites: [
      { domain: 'failed.example', balance: 0, failed_accounts: 1 },
      { domain: 'up.example', balance: 18, failed_accounts: 0 }
    ] })
    const wrapper = await mountRangeView()
    expect(wrapper.get('[data-test="upstream-balance-total"]').text()).toBe('¥18.00')
    expect(wrapper.find('[data-test="balance-refresh-error"]').exists()).toBe(false)
    await wrapper.get('[data-test="open-balance-details"]').trigger('click')
    await flushPromises()
    const rows = wrapper.findAll('[data-test="balance-detail-row"]')
    expect(rows[0].text()).toContain('¥0.00')
    expect(rows[0].text()).toContain('admin.businessHistory.balanceAccountsFailed')
    expect(rows[1].text()).toContain('¥18.00')
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥1,174.31')
    await wrapper.get('[data-test="history-all"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="upstream-balance-total"]').text()).toBe('¥18.00')
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥8,914.97')
    expect(refreshBusinessBalances).toHaveBeenCalledTimes(1)
    expect(notifications.showError).not.toHaveBeenCalled()
  })

  it('完整历史使用账号余额，不受资产账本余额缺失影响', async () => {
    getBusinessSummary.mockResolvedValue({ ...response, ledger: { ...response.ledger, total_balance: null } })
    const wrapper = mountAllView()
    await flushPromises()
    await wrapper.get('[data-test="history-all"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="upstream-balance-total"]').text()).toBe('¥328.00')
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥8,604.97')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('¥-8,524.97')
    expect(notifications.showError).not.toHaveBeenCalled()
  })

  it('全部账号余额为零是有效值，仍按总充值减余额计算', async () => {
    getBusinessSummary.mockResolvedValue({ ...response, ledger: { ...response.ledger, total_balance: 0 } })
    refreshBusinessBalances.mockResolvedValue({ total_balance: 0, failed_accounts: 0, sites: [], refreshed_at: '' })
    const wrapper = await mountView()
    await wrapper.get('[data-test="history-all"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="upstream-balance-total"]').text()).toBe('¥0.00')
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥8,932.97')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('¥-8,852.97')
  })

  it('余额刷新重新查询全量账号，不提交日期草稿、不重新查询历史', async () => {
    const wrapper = await mountView()
    getBusinessSummary.mockClear()
    await editDates(wrapper, '2026-08-01')
    await wrapper.get('[data-test="refresh-upstream-balance"]').trigger('click')
    await flushPromises()
    expect(getBusinessSummary).not.toHaveBeenCalled()
    expect(refreshBusinessBalances).toHaveBeenCalledTimes(2)
    expect(refreshBusinessBalances).toHaveBeenLastCalledWith()
    expect(wrapper.get('[data-test="applied-range"]').text()).toBe('2026-07-09 ～ 2026-08-17')
  })

  it('切换历史日期不重新探测账号，也不改变总余额', async () => {
    const wrapper = await mountView()
    getBusinessSummary.mockResolvedValue({ ...response, ledger: { ...response.ledger, closing_balance: 10 } })
    await applyDates(wrapper, '2026-08-01', '2026-08-10')
    expect(wrapper.get('[data-test="upstream-balance-total"]').text()).toBe('¥328.00')
    expect(refreshBusinessBalances).toHaveBeenCalledTimes(1)
  })

  it('重新获取失败不再展示上轮成功金额，不冒充零余额', async () => {
    const wrapper = await mountView()
    refreshBusinessBalances.mockRejectedValueOnce(new Error('余额读取失败'))
    await wrapper.get('[data-test="refresh-upstream-balance"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="upstream-balance-total"]').text()).toBe('--')
    expect(wrapper.get('[data-test="balance-refresh-error"]').text()).toContain('admin.businessHistory.balanceRefreshFailed')
    expect(wrapper.get('[data-test="refresh-upstream-balance"]').attributes('disabled')).toBeUndefined()
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('--')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('--')
  })

  it('余额刷新期间禁用重复刷新，日期查询完成不覆盖余额结果', async () => {
    const wrapper = await mountView()
    let resolveBalance!: (value: unknown) => void
    refreshBusinessBalances.mockReturnValueOnce(new Promise(resolve => { resolveBalance = resolve }))
    await wrapper.get('[data-test="refresh-upstream-balance"]').trigger('click')
    expect(wrapper.get('[data-test="refresh-upstream-balance"]').attributes('disabled')).toBeDefined()
    await applyDates(wrapper, '2026-08-01', '2026-08-10')
    resolveBalance({ total_balance: 200, failed_accounts: 0, sites: [], refreshed_at: '2026-08-17T02:01:00Z' })
    await flushPromises()
    expect(wrapper.get('[data-test="upstream-balance-total"]').text()).toBe('¥200.00')
    expect(wrapper.get('[data-test="applied-range"]').text()).toBe('2026-08-01 ～ 2026-08-10')
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥1,174.31')
  })

  it('只读预览使用快照时间和提示，不把已有余额标成实时获取', async () => {
    refreshBusinessBalances.mockResolvedValue({ preview_only: true, total_balance: 328, failed_accounts: 0, sites: [], refreshed_at: '2026-08-16T01:00:00Z' })
    const wrapper = await mountView()
    expect(wrapper.get('[data-test="upstream-balance-snapshot-hint"]').text()).toBe('admin.businessHistory.balancePreviewSnapshot')
  })

  it('全部余额明细与卡片使用同一批域名最小余额', async () => {
    const wrapper = await mountView()
    await wrapper.get('[data-test="history-all"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="open-balance-details"]').trigger('click')
    await flushPromises()
    expect(assets).not.toHaveBeenCalled()
    const row = wrapper.get('[data-test="balance-detail-row"]')
    expect(row.text()).toContain('up.example')
    expect(row.text()).toContain('¥328.00')
    expect(wrapper.get('[data-test="balance-detail-total"]').text()).toBe('¥328.00')
  })

  it('北京时间跨日时默认结束日不随浏览器当地日期偏移', async () => {
    vi.setSystemTime(new Date('2026-08-17T00:30:00+08:00'))
    const wrapper = await mountView()
    await flushPromises()

    expect(getBusinessSummary).toHaveBeenCalledWith({ start_date: '2026-07-09', end_date: '2026-08-17' })
    wrapper.unmount()
  })

  it('日内资产边界估值按余额口径计算消费收益', async () => {
    const wrapper = await mountRangeView()
    await flushPromises()

    expect(getBusinessSummary).toHaveBeenCalledWith({ start_date: '2026-07-09', end_date: '2026-08-17' })
    expect(wrapper.get('[data-test="range-requests"]').text()).toContain('123')
    expect(wrapper.get('[data-test="range-tokens"]').text()).toContain('2.00K')
    expect(wrapper.get('[data-test="range-consumption"]').text()).toContain('¥20.00')
    expect(wrapper.get('[data-test="range-consumption"]').text()).toContain('¥18.00')
    expect(wrapper.get('[data-test="user-total-recharge"]').text()).toBe('¥120.00')
    expect(wrapper.get('[data-test="user-balance-total"]').text()).toBe('¥321.45')
    expect(wrapper.get('[data-test="upstream-recharge-total"]').text()).toBe('¥1,234.56')
    expect(wrapper.get('[data-test="upstream-balance-total"]').text()).toBe('¥328.00')
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥1,174.31')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('¥-1,154.31')
    expect(wrapper.get('[data-test="recharge-difference"]').text()).toBe('¥-1,114.56')
    expect(wrapper.get('[data-test="user-balance-snapshot-hint"]').text()).toBe('admin.businessHistory.asOfNow')
    expect(wrapper.get('[data-test="upstream-balance-snapshot-hint"]').text()).toBe('admin.businessHistory.balanceRefreshedAt')
    expect(wrapper.get('[data-test="ledger-status"]').text()).toContain('admin.businessHistory.ledgerInexactBoundary')
    expect(wrapper.get('[data-test="token-breakdown"]').text()).toContain('1.00K')
    expect(wrapper.get('[data-test="token-breakdown"]').text()).toContain('700')
  })

  it('选定日期存在资产区间估值时使用余额账本，不使用请求成本', async () => {
    const wrapper = await mountRangeView()
    await flushPromises()
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥1,174.31')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('¥-1,154.31')
  })

  it('明确标注排除管理员后的消费口径', () => {
    expect(zhBusinessHistory.businessHistory.excludingAdmin).toBe("消费总额（已排除 admin{'@'}example.com）")
    expect(enBusinessHistory.businessHistory.excludingAdmin).toBe("消费总额（已排除 admin{'@'}example.com）")
    expect(zhBusinessHistory.businessHistory.userTotalRecharge).toBe('用户总充值')
    expect(zhBusinessHistory.businessHistory.upstreamRechargeTotal).toBe('上游总充值')
    expect(enBusinessHistory.businessHistory.upstreamRechargeTotal).toBe('上游总充值')
  })

  it('不再显示与页面标题重复的经营历史说明', async () => {
    const wrapper = await mountView()
    await flushPromises()

    expect(wrapper.text()).not.toContain('按日期查询永久保存的请求数、Token 和消费汇总')
    expect(wrapper.find('h1').exists()).toBe(false)
  })

  it('复用 AppLayout 的页面内边距', async () => {
    const wrapper = await mountView()
    await flushPromises()

    const content = wrapper.get('[data-test="business-history-content"]')
    expect(content.classes()).toContain('space-y-6')
    expect(content.classes().some((className) => /^(?:sm:)?p[xy]-/.test(className))).toBe(false)
  })

  it('按管理员选择的日期范围重新查询', async () => {
    const wrapper = await mountView()
    await flushPromises()

    await applyDates(wrapper, '2026-08-01', '2026-08-10')

    expect(getBusinessSummary).toHaveBeenLastCalledWith({ start_date: '2026-08-01', end_date: '2026-08-10' })
  })

  it('每日明细倒序、趋势图升序，累计收益读取全部历史账本口径', async () => {
    const wrapper = await mountRangeView()
    await flushPromises()

    const rows = wrapper.findAll('[data-test="history-daily-row"]')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('2026-08-17')
    expect(rows[1].text()).toContain('2026-08-16')
    expect(rows[0].get('[data-test="history-cumulative-profit"]').text()).toBe('¥13,581.93')
    expect(rows[1].get('[data-test="history-cumulative-profit"]').text()).toBe('¥13,081.93')

    const chart = wrapper.findComponent({ name: 'Line' })
    expect((chart.props('data') as any).labels).toEqual(['2026-08-16', '2026-08-17'])
  })

  it('区间余额弹窗也展示全维度账号余额，历史边界另作说明', async () => {
    const wrapper = await mountView()
    await flushPromises()
    await wrapper.get('[data-test="open-balance-details"]').trigger('click')
    await flushPromises()
    expect(assets).not.toHaveBeenCalled()
    expect(wrapper.get('[data-test="balance-detail-total"]').text()).toBe('¥328.00')
    expect(wrapper.get('[data-test="balance-detail-row"]').text()).toContain('up.example')
    expect(wrapper.get('[data-test="details-dialog"]').text()).toContain('admin.businessHistory.boundaryBalances')
  })

  it('充值弹窗使用已查询日期，输入框尚未查询的修改不影响明细', async () => {
    rechargeSummary.mockResolvedValue({ total_amount: 80, sites: [{ site_id: 1, site_name: '站点甲', total_amount: 80, items: [{ id: 1, occurred_at: '2026-08-16T01:00:00Z', amount: 80, record_type: 'recharge', note: '余额增量自动识别' }] }] })
    const wrapper = await mountView()
    await flushPromises()
    await editDates(wrapper, '2026-08-01')
    await wrapper.get('[data-test="open-recharge-details"]').trigger('click')
    await flushPromises()
    expect(rechargeSummary).toHaveBeenCalledWith({ start_time: '2026-07-09T00:00:00+08:00', end_time: '2026-08-17T23:59:59.999999+08:00' })
    expect(wrapper.get('[data-test="recharge-detail-row"]').text()).toContain('¥80.00')
    expect(wrapper.get('[data-test="details-dialog"]').text()).toContain('站点甲')
  })

  it('总收益弹窗保留已有累计值，缺失当天收益不使用每日请求估算', async () => {
    const wrapper = await mountRangeView()
    await flushPromises()
    await wrapper.get('[data-test="open-profit-details"]').trigger('click')
    const rows = wrapper.findAll('[data-test="profit-detail-row"]')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('2026-08-17')
    expect(rows[0].text()).toContain('¥500.00')
    expect(rows[0].text()).toContain('¥13,581.93')
    expect(rows[1].text()).toContain('--')
  })

  it('历史边界缺失时不以请求成本或当前余额兜底', async () => {
    getBusinessSummary.mockResolvedValue({
      ...response,
      range_user_balance_total: null,
      range_upstream_balance_total: null,
      range_balance_snapshot_date: null,
      ledger: { ...response.ledger, opening_balance: null, closing_balance: null, range_consumption: null, range_profit: null, range_consumption_estimate: null, range_profit_estimate: null, range_status: 'missing_boundary' }
    })
    const wrapper = await mountRangeView()
    await flushPromises()

    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('--')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('--')
    expect(wrapper.get('[data-test="user-balance-total"]').text()).toBe('¥321.45')
    expect(wrapper.get('[data-test="upstream-balance-total"]').text()).toBe('¥328.00')
    expect(wrapper.get('[data-test="user-balance-snapshot-hint"]').text()).toBe('admin.businessHistory.asOfNow')
  })

  it('缺少期初余额时即使本站消费超过上游充值也不改用请求估算', async () => {
    getBusinessSummary.mockResolvedValue({
      ...response,
      range_upstream_recharge_total: 33712.97,
      range: { ...response.range, actual_cost: 58834.31, upstream_cost: 39984.81 },
      daily: [{ ...response.daily[0], upstream_cost: 39984.81 }],
      ledger: { ...response.ledger, opening_balance: null, closing_balance: 458.77, range_consumption_estimate: null, range_profit_estimate: null, range_status: 'missing_boundary' }
    })
    const wrapper = await mountRangeView()
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('--')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('--')
    expect(wrapper.get('[data-test="ledger-status"]').text()).toBe('admin.businessHistory.ledgerMissingBoundary')
    // 使用记录明细保留原始字段，但不参与总消费或收益计算。
    expect(wrapper.get('[data-test="history-daily-row"]').text()).toContain('¥39,984.81')
  })

  it.each(['range_consumption_estimate', 'range_consumption'] as const)('资产区间 %s 字段存在时使用余额账本计算', async field => {
    getBusinessSummary.mockResolvedValue({ ...response, ledger: {
      ...response.ledger, range_status: field === 'range_consumption' ? 'available' : 'inexact_boundary', range_consumption_estimate: null, [field]: 1300
    }, range: { ...response.range, upstream_cost: 1300 } })
    const wrapper = await mountRangeView()
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥1,300.00')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('¥-1,280.00')
  })

  it('超额消费没有历史期末余额时不借用当前余额、不把缺失补零', async () => {
    getBusinessSummary.mockResolvedValue({ ...response, ledger: {
      ...response.ledger, closing_balance: null, range_consumption_estimate: 1300, range_status: 'missing_boundary'
    }, range: { ...response.range, upstream_cost: 1300 } })
    const wrapper = await mountRangeView()
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('--')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('--')
    expect(wrapper.get('[data-test="ledger-status"]').text()).toBe('admin.businessHistory.ledgerMissingBoundary')
  })

  it('期末余额为零时保留账本已计算出的区间消费', async () => {
    getBusinessSummary.mockResolvedValue({ ...response, ledger: {
      ...response.ledger, closing_balance: 0, range_consumption_estimate: 1300
    }, range: { ...response.range, upstream_cost: 1300 } })
    const wrapper = await mountRangeView()
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥1,300.00')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('¥-1,280.00')
  })

  it('余额账本消费不受请求成本或区间充值大小影响', async () => {
    getBusinessSummary.mockResolvedValue({ ...response, ledger: { ...response.ledger, range_consumption_estimate: 1300 }, range: { ...response.range, upstream_cost: 1300 } })
    const wrapper = await mountRangeView()
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥1,300.00')
    getBusinessSummary.mockResolvedValue({ ...response, ledger: {
      ...response.ledger, range_consumption_estimate: 1234.56, range_profit_estimate: -1214.56
    }, range: { ...response.range, upstream_cost: 1234.56 } })
    await applyDates(wrapper, '2026-08-01', '2026-08-10')
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥1,234.56')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('¥-1,214.56')
    expect(wrapper.get('[data-test="ledger-status"]').text()).toBe('admin.businessHistory.ledgerInexactBoundary')
  })

  it('收益趋势同图展示全部账号与排除 admin 两条线', async () => {
    const wrapper = await mountView()
    await flushPromises()

    const profitButton = wrapper.findAll('button').find((button) => button.text() === 'admin.businessHistory.profitTrend')
    expect(profitButton).toBeTruthy()
    await profitButton!.trigger('click')

    const chart = wrapper.findComponent({ name: 'Line' })
    const datasets = (chart.props('data') as any).datasets
    expect(datasets).toHaveLength(2)
    expect(datasets[0].label).toBe('admin.businessHistory.profitLegendAll')
    expect(datasets[0].data).toEqual([null, 500])
    expect(datasets[1].label).toBe('admin.businessHistory.profitLegendExcludingAdmin')
    expect(datasets[1].data).toEqual([null, null])
    expect((chart.props('options') as any).plugins.legend.display).toBe(true)
  })

  it('零请求成本正常显示，不视为缺失', async () => {
    getBusinessSummary.mockResolvedValue({
      ...response,
      range_upstream_recharge_total: 120,
      range: { ...response.range, upstream_cost: 0 },
      ledger: { ...response.ledger, range_consumption_estimate: 0, range_profit_estimate: 0 }
    })
    const wrapper = await mountRangeView()
    await flushPromises()
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('¥0.00')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('¥20.00')
    expect(wrapper.get('[data-test="recharge-difference"]').text()).toBe('¥0.00')
  })

  it('站点范围变化时不以请求成本估算代替资产账本', async () => {
    getBusinessSummary.mockResolvedValue({ ...response, ledger: {
      ...response.ledger, range_status: 'site_scope_changed', range_consumption_estimate: null, range_profit_estimate: null
    } })
    const wrapper = await mountRangeView()
    await flushPromises()
    expect(wrapper.get('[data-test="upstream-total-consumption"]').text()).toBe('--')
    expect(wrapper.get('[data-test="total-profit"]').text()).toBe('--')
    expect(wrapper.get('[data-test="ledger-status"]').text()).toBe('admin.businessHistory.ledgerScopeChanged')
  })

  it('查询失败后保留上次成功区间，不把旧数字标成新日期', async () => {
    const wrapper = await mountView()
    await flushPromises()
    getBusinessSummary.mockRejectedValueOnce(new Error('读取失败'))
    await applyDates(wrapper, '2026-08-01', '2026-08-17')
    expect(wrapper.get('[data-test="applied-range"]').text()).toBe('2026-07-09 ～ 2026-08-17')
    expect(notifications.showError).toHaveBeenCalled()
  })

  it('没有每日汇总时显示历史暂无统计数据', async () => {
    getBusinessSummary.mockResolvedValue({ ...response, daily: [] })
    const wrapper = await mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('admin.businessHistory.noData')
    expect(wrapper.find('[data-test="business-history-chart"]').exists()).toBe(false)
  })
})
