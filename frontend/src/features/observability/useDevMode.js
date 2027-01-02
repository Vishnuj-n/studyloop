import { ref, watch } from 'vue'
import { getDiagnosticsSummary } from '../../services/appApi'
import { useToast } from '../../composables/useToast'

export const DEV_MODE_STORAGE_KEY = 'studyloop_dev_mode_enabled'
export const ERROR_BADGE_POLL_INTERVAL_MS = 15000

const devModeEnabled = ref(localStorage.getItem(DEV_MODE_STORAGE_KEY) === 'true')
const unresolvedErrorCount = ref(0)
let hasLoadedBaseline = false
let pollTimer = null

watch(devModeEnabled, (newVal) => {
  const enabled = Boolean(newVal)
  localStorage.setItem(DEV_MODE_STORAGE_KEY, String(enabled))
  if (!enabled) {
    unresolvedErrorCount.value = 0
    hasLoadedBaseline = false
    stopErrorBadgePolling()
  }
})

async function refreshErrorBadge() {
  if (!devModeEnabled.value) {
    unresolvedErrorCount.value = 0
    hasLoadedBaseline = false
    return
  }
  try {
    const res = await getDiagnosticsSummary()
    if (res?.summary) {
      const nextCount = Number(res.summary.unresolved_errors || 0)
      if (hasLoadedBaseline && nextCount > unresolvedErrorCount.value) {
        const delta = nextCount - unresolvedErrorCount.value
        const { showError } = useToast()
        showError(
          `${delta} new runtime ${delta === 1 ? 'issue' : 'issues'} detected. Open Settings → Observability for details.`,
          'Observability Alert'
        )
      }
      unresolvedErrorCount.value = nextCount
      hasLoadedBaseline = true
    }
  } catch {
    // Ignore badge fetch errors during startup or tests
  }
}

function startErrorBadgePolling() {
  stopErrorBadgePolling()
  if (!devModeEnabled.value) return
  refreshErrorBadge()
  pollTimer = setInterval(() => {
    refreshErrorBadge()
  }, ERROR_BADGE_POLL_INTERVAL_MS)
}

function stopErrorBadgePolling() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

export function useDevMode() {
  return {
    devModeEnabled,
    unresolvedErrorCount,
    refreshErrorBadge,
    startErrorBadgePolling,
    stopErrorBadgePolling,
  }
}
