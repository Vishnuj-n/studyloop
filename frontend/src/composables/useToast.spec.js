import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useToast } from './useToast'

const DISMISS_KEY = 'studyloop_dismiss_429_banner'

describe('useToast', () => {
  let toastApi

  beforeEach(() => {
    vi.useFakeTimers()
    localStorage.clear()
    toastApi = useToast()
    toastApi.hideToast()
    toastApi.hideRateLimitBanner(false)
    toastApi.resetRateLimitDismissal()
  })

  afterEach(() => {
    toastApi.hideToast()
    toastApi.hideRateLimitBanner(false)
    localStorage.clear()
    vi.useRealTimers()
  })

  it('ignores empty or falsy messages', () => {
    toastApi.showToast('')
    toastApi.showToast(null)
    toastApi.showToast(undefined)

    expect(toastApi.toast.value.show).toBe(false)
  })

  it('auto-hides after duration when duration > 0 and persists when duration <= 0', () => {
    toastApi.showToast('Saved', 'Notice', 'notice', 1500)
    expect(toastApi.toast.value).toEqual({
      show: true,
      title: 'Notice',
      message: 'Saved',
      type: 'notice',
    })

    vi.advanceTimersByTime(1499)
    expect(toastApi.toast.value.show).toBe(true)

    vi.advanceTimersByTime(1)
    expect(toastApi.toast.value.show).toBe(false)

    toastApi.showToast('Sticky', 'Info', 'notice', 0)
    vi.advanceTimersByTime(60000)
    expect(toastApi.toast.value.show).toBe(true)
  })

  it('replaces the active timer when a second toast is shown before expiry', () => {
    toastApi.showToast('First', 'Error', 'error', 1000)
    vi.advanceTimersByTime(700)

    toastApi.showToast('Second', 'Notice', 'notice', 1000)
    vi.advanceTimersByTime(500)
    expect(toastApi.toast.value.show).toBe(true)
    expect(toastApi.toast.value.message).toBe('Second')

    vi.advanceTimersByTime(500)
    expect(toastApi.toast.value.show).toBe(false)
  })

  it('hideToast immediately hides and clears pending timer', () => {
    toastApi.showNotice('Heads up')
    expect(toastApi.toast.value.show).toBe(true)

    toastApi.hideToast()
    expect(toastApi.toast.value.show).toBe(false)
  })

  it.each([
    'HTTP 429 Too Many Requests',
    'RESOURCE_EXHAUSTED from Gemini',
    'Provider rate limit reached',
    'rate_limit_exceeded',
    'Quota exceeded for today',
    'TPM limit hit',
    'RPM limit hit',
  ])('triggers rateLimitBanner on error toast matching "%s"', (msg) => {
    toastApi.showError(msg)

    expect(toastApi.rateLimitBanner.value).toEqual({
      show: true,
      title: 'AI Rate Limit Reached (HTTP 429)',
      message: msg,
    })
  })

  it('preserves custom error title on rateLimitBanner and ignores 429 text on notice toasts', () => {
    toastApi.showNotice('Error 429 info only')
    expect(toastApi.rateLimitBanner.value.show).toBe(false)

    toastApi.showError('429 from OpenAI', 'Custom Title')
    expect(toastApi.rateLimitBanner.value.show).toBe(true)
    expect(toastApi.rateLimitBanner.value.title).toBe('Custom Title')
  })

  it('respects permanent 429 banner dismissal and resetRateLimitDismissal', () => {
    toastApi.showError('429 first')
    expect(toastApi.rateLimitBanner.value.show).toBe(true)

    toastApi.hideRateLimitBanner(true)
    expect(toastApi.rateLimitBanner.value.show).toBe(false)
    expect(localStorage.getItem(DISMISS_KEY)).toBe('true')

    toastApi.showError('429 while dismissed')
    expect(toastApi.rateLimitBanner.value.show).toBe(false)

    toastApi.resetRateLimitDismissal()
    expect(localStorage.getItem(DISMISS_KEY)).toBeNull()

    toastApi.showError('429 after reset')
    expect(toastApi.rateLimitBanner.value.show).toBe(true)
  })
})
