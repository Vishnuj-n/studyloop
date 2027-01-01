import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'

const getDiagnosticsSummaryMock = vi.fn()
const showErrorMock = vi.fn()

vi.mock('../../services/appApi', () => ({
  getDiagnosticsSummary: () => getDiagnosticsSummaryMock(),
}))

vi.mock('../../composables/useToast', () => ({
  useToast: () => ({
    showError: showErrorMock,
  }),
}))

describe('useDevMode live observability alerts', () => {
  let useDevMode
  let DEV_MODE_STORAGE_KEY
  let ERROR_BADGE_POLL_INTERVAL_MS

  beforeEach(async () => {
    vi.resetModules()
    vi.useFakeTimers()
    localStorage.clear()
    getDiagnosticsSummaryMock.mockReset()
    showErrorMock.mockReset()

    const mod = await import('./useDevMode.js')
    useDevMode = mod.useDevMode
    DEV_MODE_STORAGE_KEY = mod.DEV_MODE_STORAGE_KEY
    ERROR_BADGE_POLL_INTERVAL_MS = mod.ERROR_BADGE_POLL_INTERVAL_MS
  })

  afterEach(() => {
    const api = useDevMode?.()
    api?.stopErrorBadgePolling?.()
    vi.useRealTimers()
  })

  it('does not fetch diagnostics or toast when dev mode is disabled', async () => {
    const { devModeEnabled, unresolvedErrorCount, refreshErrorBadge, startErrorBadgePolling } = useDevMode()
    expect(devModeEnabled.value).toBe(false)

    await refreshErrorBadge()
    startErrorBadgePolling()
    await vi.advanceTimersByTimeAsync(ERROR_BADGE_POLL_INTERVAL_MS * 2)

    expect(getDiagnosticsSummaryMock).not.toHaveBeenCalled()
    expect(showErrorMock).not.toHaveBeenCalled()
    expect(unresolvedErrorCount.value).toBe(0)
  })

  it('sets baseline on first fetch without toasting, then toasts when unresolved count increases', async () => {
    localStorage.setItem(DEV_MODE_STORAGE_KEY, 'true')
    vi.resetModules()
    const mod = await import('./useDevMode.js')
    useDevMode = mod.useDevMode
    const { unresolvedErrorCount, refreshErrorBadge } = useDevMode()

    getDiagnosticsSummaryMock.mockResolvedValueOnce({ summary: { unresolved_errors: 2 } })
    await refreshErrorBadge()
    expect(unresolvedErrorCount.value).toBe(2)
    expect(showErrorMock).not.toHaveBeenCalled()

    // Same count -> no toast
    getDiagnosticsSummaryMock.mockResolvedValueOnce({ summary: { unresolved_errors: 2 } })
    await refreshErrorBadge()
    expect(showErrorMock).not.toHaveBeenCalled()

    // Increase by 1 -> toast
    getDiagnosticsSummaryMock.mockResolvedValueOnce({ summary: { unresolved_errors: 3 } })
    await refreshErrorBadge()
    expect(unresolvedErrorCount.value).toBe(3)
    expect(showErrorMock).toHaveBeenCalledTimes(1)
    expect(showErrorMock).toHaveBeenCalledWith(
      '1 new runtime issue detected. Open Settings → Observability for details.',
      'Observability Alert'
    )

    // Decrease -> no toast
    getDiagnosticsSummaryMock.mockResolvedValueOnce({ summary: { unresolved_errors: 0 } })
    await refreshErrorBadge()
    expect(unresolvedErrorCount.value).toBe(0)
    expect(showErrorMock).toHaveBeenCalledTimes(1)
  })

  it('polls on interval while dev mode is enabled and stops when stopped', async () => {
    localStorage.setItem(DEV_MODE_STORAGE_KEY, 'true')
    vi.resetModules()
    const mod = await import('./useDevMode.js')
    useDevMode = mod.useDevMode
    const { startErrorBadgePolling, stopErrorBadgePolling } = useDevMode()

    getDiagnosticsSummaryMock
      .mockResolvedValueOnce({ summary: { unresolved_errors: 1 } })
      .mockResolvedValueOnce({ summary: { unresolved_errors: 3 } })

    startErrorBadgePolling()
    await Promise.resolve()
    await Promise.resolve()
    expect(getDiagnosticsSummaryMock).toHaveBeenCalledTimes(1)
    expect(showErrorMock).not.toHaveBeenCalled()

    await vi.advanceTimersByTimeAsync(mod.ERROR_BADGE_POLL_INTERVAL_MS)
    expect(getDiagnosticsSummaryMock).toHaveBeenCalledTimes(2)
    expect(showErrorMock).toHaveBeenCalledWith(
      '2 new runtime issues detected. Open Settings → Observability for details.',
      'Observability Alert'
    )

    stopErrorBadgePolling()
    await vi.advanceTimersByTimeAsync(mod.ERROR_BADGE_POLL_INTERVAL_MS * 2)
    expect(getDiagnosticsSummaryMock).toHaveBeenCalledTimes(2)
  })
})
