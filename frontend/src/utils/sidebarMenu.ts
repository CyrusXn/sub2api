export interface SidebarMenuPreference {
  /** 菜单路径；仅父级折叠菜单使用 path#group 作为唯一键。 */
  key: string
  label: string
}

export interface SidebarMenuNode {
  path: string
  label: string
  expandOnly?: boolean
  children?: SidebarMenuNode[]
}

export type SidebarMenuScope = 'admin' | 'personal'
export type SidebarMenus = Record<SidebarMenuScope, SidebarMenuPreference[]>
export type SidebarMenuCatalog = Record<SidebarMenuScope, SidebarMenuNode[]>
export type SidebarVisibilityMode = 'show' | 'user' | 'all'
export type SidebarVisibilityRules = Partial<Record<string, SidebarVisibilityMode>>
export const defaultPersonalVisibility: SidebarVisibilityRules = { '/channel-status': 'user' }
export function resolvePersonalVisibility(rules?: SidebarVisibilityRules): SidebarVisibilityRules {
  return { ...defaultPersonalVisibility, ...rules }
}
export interface SidebarMenuSettings {
  adminId: number | undefined
  catalog: SidebarMenuCatalog
  preferences: SidebarMenus
  visibility: Record<SidebarMenuScope, SidebarVisibilityRules>
  save: (scope: SidebarMenuScope, preferences: SidebarMenuPreference[], visibility: SidebarVisibilityRules) => Promise<boolean>
}

export interface SidebarMenuDraft extends SidebarMenuPreference {
  defaultLabel: string
  visibility: SidebarVisibilityMode
  children?: SidebarMenuDraft[]
}

const sidebarParentByPath: Record<string, string> = {
  '/admin/channels/pricing': '/admin/channels#group',
  '/admin/channels/monitor': '/admin/channels#group',
  '/admin/risk-control': '/admin/security-audit#group',
  '/admin/prompt-audit': '/admin/security-audit#group',
  '/admin/affiliates/invites': '/admin/affiliates#group',
  '/admin/affiliates/rebates': '/admin/affiliates#group',
  '/admin/affiliates/transfers': '/admin/affiliates#group',
  '/admin/orders/dashboard': '/admin/orders#group',
  '/admin/orders': '/admin/orders#group',
  '/admin/orders/plans': '/admin/orders#group',
}

function isHidden(mode: SidebarVisibilityMode | undefined, viewer: 'user' | 'admin') {
  return mode === 'all' || (mode === 'user' && viewer === 'user')
}

export function isSidebarPageHidden(path: string, rules: SidebarVisibilityRules, viewer: 'user' | 'admin') {
  if (path === '/admin/settings') return false
  const parent = sidebarParentByPath[path]
  return isHidden(rules[path], viewer) || (!!parent && isHidden(rules[parent], viewer))
}

/** 用户端规则可只隐藏普通用户的入口，也可一并隐藏管理员视图中的同一入口。 */
export function filterSidebarMenu<T extends SidebarMenuNode>(items: T[], rules: SidebarVisibilityRules, viewer: 'user' | 'admin'): T[] {
  return items.flatMap(item => {
    const mode = rules[sidebarMenuKey(item)]
    if (item.path !== '/admin/settings' && isHidden(mode, viewer)) return []
    if (!item.children) return [item]
    const children = filterSidebarMenu(item.children, rules, viewer)
    return item.expandOnly && !children.length ? [] : [{ ...item, children }]
  })
}
const storageKey = (adminId: number) => `sub2api:sidebar-menus:${adminId}`

function cleanPreferences(value: unknown): SidebarMenuPreference[] {
  if (!Array.isArray(value)) return []
  const unique = new Map<string, SidebarMenuPreference>()
  for (const item of value) {
    if (typeof item?.key !== 'string' || !item.key.startsWith('/') || typeof item.label !== 'string') continue
    unique.set(item.key, { key: item.key, label: item.label.trim().slice(0, 40) })
  }
  return [...unique.values()]
}

export function readSidebarMenus(adminId?: number): SidebarMenus {
  if (adminId) {
    try {
      const saved = JSON.parse(localStorage.getItem(storageKey(adminId)) || 'null')
      return { admin: cleanPreferences(saved?.admin), personal: cleanPreferences(saved?.personal) }
    } catch { /* 存储不可用或数据无效，沿用默认菜单。 */ }
  }
  return { admin: [], personal: [] }
}

export function saveSidebarMenu(adminId: number, scope: SidebarMenuScope, preferences: SidebarMenuPreference[]): boolean {
  try {
    const menus = readSidebarMenus(adminId)
    menus[scope] = cleanPreferences(preferences)
    localStorage.setItem(storageKey(adminId), JSON.stringify(menus))
    return true
  } catch { return false }
}

export function sidebarMenuKey(item: SidebarMenuNode) {
  return item.expandOnly ? `${item.path}#group` : item.path
}

function preferenceOrder(items: SidebarMenuPreference[]) {
  return new Map(items.map((item, index) => [item.key, { index, label: item.label.trim() }]))
}

/** 只调整当前可见菜单；配置不会把隐藏项恢复，也不会改变层级。 */
export function applySidebarMenu<T extends SidebarMenuNode>(items: T[], preferences: SidebarMenuPreference[]): T[] {
  if (!preferences.length) return items
  const order = preferenceOrder(preferences)
  function arrange<U extends SidebarMenuNode>(nodes: U[]): U[] {
    return nodes
      .map((item, sourceIndex) => {
        const preference = order.get(sidebarMenuKey(item))
        return {
          item: {
            ...item,
            ...(preference?.label ? { label: preference.label } : {}),
            ...(item.children ? { children: arrange(item.children) } : {}),
          } as U,
          sourceIndex,
          order: preference?.index,
        }
      })
      .sort((a, b) => (a.order ?? Number.MAX_SAFE_INTEGER) - (b.order ?? Number.MAX_SAFE_INTEGER) || a.sourceIndex - b.sourceIndex)
      .map(entry => entry.item)
  }
  return arrange(items)
}

export function makeSidebarMenuDraft(items: SidebarMenuNode[], preferences: SidebarMenuPreference[], visibility: SidebarVisibilityRules = {}): SidebarMenuDraft[] {
  function arrange(nodes: SidebarMenuNode[]): SidebarMenuDraft[] {
    return applySidebarMenu(nodes, preferences.map(({ key }) => ({ key, label: '' }))).map(item => {
      const key = sidebarMenuKey(item)
      return { key, defaultLabel: item.label, label: preferences.find(entry => entry.key === key)?.label ?? '', visibility: visibility[key] ?? 'show', children: item.children && arrange(item.children) }
    })
  }
  return arrange(items)
}

/** 根据菜单实际归属匹配页面，而不是猜测路由前缀。 */
export function sidebarTitleOverride(
  path: string,
  items: SidebarMenuNode[],
  preferences: SidebarMenuPreference[],
): string | undefined {
  const match = preferences.find(item => item.key === path)
  if (!match?.label.trim()) return undefined
  const hasPage = (nodes: SidebarMenuNode[]): boolean => nodes.some(item =>
    (!item.expandOnly && item.path === path) || (item.children && hasPage(item.children)),
  )
  return hasPage(items) ? match.label.trim() : undefined
}
