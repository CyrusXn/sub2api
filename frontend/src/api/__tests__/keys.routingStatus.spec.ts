import { afterEach, expect, it, vi } from 'vitest'
import { routingStatus } from '../keys'

const { get } = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../client', () => ({ apiClient: { get } }))

afterEach(() => { vi.unstubAllEnvs() })

it('仅开发预览兼容已有路由但尚无开关的旧版后端，尊重明确关闭和读取失败', async () => {
  vi.stubEnv('VITE_DEV_PROXY_TARGET', 'http://127.0.0.1:18090')
  const legacy = { status: 400, code: 400, message: 'Invalid key ID' }
  get.mockRejectedValueOnce(legacy)
  await expect(routingStatus()).resolves.toEqual({ enabled: true })
  get.mockResolvedValueOnce({ data: { enabled: false } })
  await expect(routingStatus()).resolves.toEqual({ enabled: false })
  const failure = { status: 503, message: 'unavailable' }
  get.mockRejectedValueOnce(failure)
  await expect(routingStatus()).rejects.toBe(failure)
  vi.stubEnv('DEV', false)
  get.mockRejectedValueOnce(legacy)
  await expect(routingStatus()).rejects.toBe(legacy)
})
