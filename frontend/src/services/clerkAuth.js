import { ref, computed } from 'vue'
import { Events } from '@wailsio/runtime'
import { startBrowserAuth, openURLInBrowser, restoreSession, getUserSession, clearSession, logFrontendEvent } from './appApi'

const isLoaded = ref(false)
const user = ref(null)
const isPro = ref(false)
const isGraceExpired = ref(false)
const isReverifying = ref(false)
const authError = ref('')
const THIRTY_DAYS_MS = 30 * 24 * 60 * 60 * 1000
const lastVerifiedAt = ref(0)

function saveLocalSession(u, proStatus, verifiedTime, graceExpired = false) {
  if (u) {
    localStorage.setItem('studyloop_user_session', JSON.stringify({
      user: u,
      isPro: !!proStatus,
      lastVerifiedAt: verifiedTime || 0,
      isGraceExpired: Boolean(graceExpired),
    }))
  } else {
    localStorage.removeItem('studyloop_user_session')
  }
}

async function waitForBridge(timeoutMs = 3000) {
  const start = Date.now()
  while (Date.now() - start < timeoutMs) {
    if (typeof window !== 'undefined' && (window?.go?.app?.App || window?.go?.main?.App)) {
      return true
    }
    await new Promise((r) => setTimeout(r, 50))
  }
  return false
}

let inFlightSync = null
let lastSyncSuccessTime = 0
const SYNC_THROTTLE_MS = 15000
let hasInitialSyncRan = false

async function syncWithBackend(force = false) {
  if (inFlightSync) {
    return inFlightSync
  }
  if (!force && lastSyncSuccessTime > 0 && Date.now() - lastSyncSuccessTime < SYNC_THROTTLE_MS) {
    return
  }

  inFlightSync = (async () => {
    try {
      const bridgeReady = await waitForBridge(2000)
      if (!bridgeReady) {
        return
      }

      // 1. Ask Go backend to verify/restore signed session.json
      await restoreSession('', '', false, 0)

      // 2. Retrieve active session state verified strictly by Go backend
      const backendSession = await getUserSession()
      if (backendSession && backendSession.userId && backendSession.email) {
        user.value = {
          id: backendSession.userId,
          email: backendSession.email,
          fullName: 'Authenticated User',
        }
        if (backendSession.verifiedAt) {
          lastVerifiedAt.value = backendSession.verifiedAt * 1000
        }
        isPro.value = Boolean(backendSession.isPro)
        isGraceExpired.value = Boolean(backendSession.isGraceExpired)
        saveLocalSession(user.value, isPro.value, lastVerifiedAt.value, isGraceExpired.value)
      } else if (backendSession && typeof backendSession === 'object') {
        // Go backend explicitly reported no session -> reset frontend auth state
        if (isPro.value || user.value) {
          console.warn('[AUTH] Go backend session invalid or missing. Resetting frontend user and isPro state to unauthenticated/free.')
          logFrontendEvent('info', 'Auth', 'backend_session_reset', { fromPro: isPro.value })
        }
        user.value = null
        isPro.value = false
        isGraceExpired.value = false
        lastVerifiedAt.value = 0
        saveLocalSession(null, false, 0, false)
      }
      lastSyncSuccessTime = Date.now()
      hasInitialSyncRan = true
    } catch (err) {
      console.warn('[AUTH] Bridge or transport error syncing session with backend:', err)
    } finally {
      inFlightSync = null
    }
  })()

  return inFlightSync
}

export async function initClerk() {
  console.log('[AUTH] initClerk() called. isSignedIn:', !!user.value, 'isPro:', isPro.value)
  isLoaded.value = true
  await syncWithBackend(true)
  return null
}

// Listen for loopback authentication callback from Go backend
if (typeof window !== 'undefined' && typeof Events?.On === 'function') {
  Events.On('clerk_auth_success', (ev) => {
    const data = ev?.data ?? ev
    const safeData = { success: data?.success, isPro: data?.isPro }
    console.log('[AUTH] Received clerk_auth_success event from Go backend:', safeData)
    logFrontendEvent('info', 'Auth', 'clerk_auth_success_received', safeData)
    if (data && data.success) {
      user.value = {
        id: data.userId || 'user_' + Date.now(),
        email: data.email || 'Pro User',
        fullName: 'Authenticated User',
      }
      isPro.value = !!data.isPro
      isGraceExpired.value = false
      lastVerifiedAt.value = Date.now()
      authError.value = ''
      saveLocalSession(user.value, isPro.value, lastVerifiedAt.value, false)
      console.log('[AUTH] Updated localStorage and memory with Pro status:', isPro.value)
      syncWithBackend(true)
    }
  })
}

// Restore saved session if present with 10-day validity check
try {
  const saved = localStorage.getItem('studyloop_user_session')
  console.log('[AUTH] Checking localStorage for saved user session...')
  if (saved) {
    const parsed = JSON.parse(saved)
    if (parsed && parsed.user) {
      user.value = parsed.user
      const savedTime = parsed.lastVerifiedAt || 0
      const isWithinGracePeriod = (Date.now() - savedTime) < THIRTY_DAYS_MS

      if (parsed.isPro && !isWithinGracePeriod) {
        console.warn('[AUTH] 30-day offline Pro grace period expired. Needs online verification.')
        isGraceExpired.value = true
        isPro.value = false
      } else {
        isGraceExpired.value = Boolean(parsed.isGraceExpired)
        isPro.value = !!parsed.isPro
      }
      lastVerifiedAt.value = savedTime || 0
      console.log('[AUTH] Restored session from localStorage: isSignedIn =', !!parsed.user, 'isPro =', isPro.value, 'withinGrace =', isWithinGracePeriod, 'isGraceExpired =', isGraceExpired.value)
    }
  } else {
    console.log('[AUTH] No saved session found in localStorage')
  }
} catch (err) {
  console.warn('[AUTH] Could not restore saved local user session:', err)
}

async function verifyProOnline() {
  if (isReverifying.value) return
  isReverifying.value = true
  authError.value = ''
  try {
    const res = await startBrowserAuth('reverify')
    if (res?.error) {
      authError.value = res.error
    }
  } catch (err) {
    authError.value = err?.message || 'Failed to check subscription online'
  } finally {
    isReverifying.value = false
  }
}

export function useClerkAuth() {
  // Only trigger background sync if initial sync hasn't run yet
  if (!hasInitialSyncRan) {
    syncWithBackend()
  }

  return {
    isLoaded: computed(() => isLoaded.value),
    isSignedIn: computed(() => !!user.value),
    user: computed(() => user.value),
    isPro: computed(() => isPro.value),
    isGraceExpired: computed(() => isGraceExpired.value),
    isReverifying: computed(() => isReverifying.value),
    verifyProOnline,
    lastVerifiedAt: computed(() => lastVerifiedAt.value),
    authError: computed(() => authError.value),
    clearAuthError: () => {
      authError.value = ''
    },
    signIn: async () => {
      console.log('[CLERK_AUTH] signIn() triggered, calling backend startBrowserAuth...')
      authError.value = ''
      try {
        const res = await startBrowserAuth('sign-in')
        console.log('[CLERK_AUTH] startBrowserAuth response:', res)
        if (res?.error) {
          throw new Error(res.error)
        }
        if (!res?.url) {
          throw new Error('Failed to start local auth listener')
        }
        return { success: true }
      } catch (err) {
        const errMsg = err?.message || String(err) || 'Failed to start authentication'
        console.error('[CLERK_AUTH] signIn error:', errMsg)
        authError.value = errMsg
        return { success: false, error: errMsg }
      }
    },
    signOut: async () => {
      console.log('[CLERK_AUTH] signOut() triggered')
      user.value = null
      isPro.value = false
      lastVerifiedAt.value = 0
      hasInitialSyncRan = false
      authError.value = ''
      localStorage.removeItem('studyloop_user_session')
      await clearSession()
    },
    openBilling: () => {
      // ponytail: direct to pricing section for early access / pro support
      openURLInBrowser('https://studyloop-landing.vercel.app/#pricing')
    },
  }
}
