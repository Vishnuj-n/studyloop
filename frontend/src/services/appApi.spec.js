import { describe, it, expect, vi, beforeEach } from 'vitest'

const mockBindings = vi.hoisted(() => {
  const ns = {}
  const recordClientDiagnostic = vi.fn().mockResolvedValue(undefined)
  const getUserSettings = vi.fn()
  const getAppEnv = vi.fn()
  const checkForUpdates = vi.fn()

  // Simulate ES module namespace semantics: read-only, non-configurable data properties.
  for (const [key, fn] of Object.entries({
    RecordClientDiagnostic: recordClientDiagnostic,
    GetUserSettings: getUserSettings,
    GetAppEnv: getAppEnv,
    CheckForUpdates: checkForUpdates,
  })) {
    Object.defineProperty(ns, key, {
      value: fn,
      writable: false,
      configurable: false,
      enumerable: true,
    })
  }
  Object.freeze(ns)

  return { ns, recordClientDiagnostic, getUserSettings, getAppEnv, checkForUpdates }
})

vi.mock('../../bindings/ai-tutor/internal/app/app.js', () => mockBindings.ns)

import { getUserSettings, getAppEnv, checkForUpdates } from './appApi'

describe('appApi instrumented bridge', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('calls read-only non-configurable namespace exports without throwing a Proxy invariant error', async () => {
    mockBindings.getUserSettings.mockResolvedValue({ theme: 'dark' })
    mockBindings.getAppEnv.mockResolvedValue('development')
    mockBindings.checkForUpdates.mockResolvedValue({ update_available: false })

    await expect(getUserSettings()).resolves.toEqual({ theme: 'dark' })
    await expect(getAppEnv()).resolves.toBe('development')
    await expect(checkForUpdates()).resolves.toEqual({ update_available: false })
  })

  it('reports resolved RPC errors to RecordClientDiagnostic', async () => {
    mockBindings.getUserSettings.mockResolvedValue({ error: 'database locked' })

    const res = await getUserSettings()
    expect(res).toEqual({ error: 'database locked' })
    expect(mockBindings.recordClientDiagnostic).toHaveBeenCalledWith(
      'rpc_error',
      'ERROR',
      'rpc:GetUserSettings',
      'database locked',
      ''
    )
  })

  it('reports rejected RPC promises and rethrows the error', async () => {
    const err = new Error('network down')
    mockBindings.getAppEnv.mockRejectedValue(err)

    await expect(getAppEnv()).rejects.toThrow('network down')
    expect(mockBindings.recordClientDiagnostic).toHaveBeenCalledWith(
      'rpc_error',
      'ERROR',
      'rpc:GetAppEnv',
      'network down',
      expect.any(String)
    )
  })
})
