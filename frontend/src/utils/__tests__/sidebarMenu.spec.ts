import { describe, expect, it } from 'vitest'
import { applySidebarMenu, filterSidebarMenu, makeSidebarMenuDraft, readSidebarMenus, saveSidebarMenu, sidebarTitleOverride } from '../sidebarMenu'

describe('侧栏菜单定制', () => {
  const items = [
    { path: '/admin/orders', label: '订单父菜单', expandOnly: true, children: [
      { path: '/admin/orders/dashboard', label: '统计' },
      { path: '/admin/orders', label: '订单列表' },
    ] },
    { path: '/admin/support', label: '客服工作台' },
  ]
  const admin = [
    { key: '/admin/support', label: '访客咨询' },
    { key: '/admin/orders#group', label: '支付' },
    { key: '/admin/orders', label: '全部订单' },
  ]
  it('排序和改名不移动子项层级，也不恢复已隐藏的菜单', () => {
    expect(applySidebarMenu(items, [{ key: '/admin/hidden', label: '隐藏' }, ...admin])).toEqual([
      { path: '/admin/support', label: '访客咨询' },
      { path: '/admin/orders', label: '支付', expandOnly: true, children: [
        { path: '/admin/orders', label: '全部订单' },
        { path: '/admin/orders/dashboard', label: '统计' },
      ] },
    ])
    expect(items[0].label).toBe('订单父菜单')
  })
  it('标题使用子菜单名称而不是同路径的折叠组名称', () => {
    expect(sidebarTitleOverride('/admin/orders', items, admin)).toBe('全部订单')
  })
  it('默认显示，用户端规则仅影响目标角色且编辑器仍能恢复', () => {
    const personal = [{ path: '/keys', label: '密钥' }, { path: '/usage', label: '用量' }]
    const rules = { '/keys': 'user', '/usage': 'all' } as const
    expect(filterSidebarMenu(personal, {}, 'user')).toEqual(personal)
    expect(filterSidebarMenu(personal, rules, 'user')).toEqual([])
    expect(filterSidebarMenu(personal, rules, 'admin')).toEqual([personal[0]])
    expect(makeSidebarMenuDraft(personal, [], rules).map(row => row.visibility)).toEqual(['user', 'all'])
    expect(makeSidebarMenuDraft(personal, []).map(row => row.visibility)).toEqual(['show', 'show'])
  })
  it('收起没有可见子项的分组，同时保留进入系统设置的入口', () => {
    const settings = { path: '/admin/settings', label: '系统设置' }
    const rules = { '/admin/orders': 'all', '/admin/orders/dashboard': 'all', '/admin/settings': 'all' } as const
    expect(filterSidebarMenu([...items, settings], rules, 'admin')).toEqual([items[1], settings])
  })
  it('在管理员简易模式和自定义页面按菜单实际归属显示标题', () => {
    const preferences = [{ key: '/keys', label: '快捷密钥' }, { key: '/custom/42', label: '运维手册' }]
    expect(sidebarTitleOverride('/keys', [...items, { path: '/keys', label: '密钥' }], preferences)).toBe('快捷密钥')
    expect(sidebarTitleOverride('/custom/42', [{ path: '/custom/42', label: '文档' }], preferences)).toBe('运维手册')
    expect(sidebarTitleOverride('/custom/42', [], preferences)).toBeUndefined()
    expect(sidebarTitleOverride('/admin/orders', items, [{ key: '/admin/orders#group', label: '支付' }])).toBeUndefined()
    expect(sidebarTitleOverride('/keys', [{ path: '/keys', label: '密钥' }], [{ key: '/keys', label: '  ' }])).toBeUndefined()
  })
  it('同一浏览器以管理员 ID 隔离，并分别保存与恢复两组菜单', () => {
    localStorage.clear()
    expect(saveSidebarMenu(1, 'admin', admin)).toBe(true)
    expect(saveSidebarMenu(1, 'personal', [{ key: '/keys', label: '我的密钥' }])).toBe(true)
    expect(readSidebarMenus(2)).toEqual({ admin: [], personal: [] })
    expect(readSidebarMenus(1).admin).toEqual(admin)
    expect(saveSidebarMenu(1, 'admin', [])).toBe(true)
    expect(readSidebarMenus(1)).toEqual({ admin: [], personal: [{ key: '/keys', label: '我的密钥' }] })
  })
})
