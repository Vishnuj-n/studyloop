import { ref, watch } from 'vue'
import { getDiagnosticsSummary } from '../../services/appApi'

export const DEV_MODE_STORAGE_KEY = 'studyloop_dev_mode_enabled'

const devModeEnabled = ref(localStorage.getItem(DEV_MODE_STORAGE_KEY) === 'true')
const unresolvedErrorCount = ref(0)

watch(devModeEnabled, (newVal) => {
  localStorage.setItem(DEV_MODE_STORAGE_KEY, String(Boolean(newVal)))
})

async function refreshErrorBadge() {
  if (!devModeEnabled.value) {
    unresolvedErrorCount.value = 0
    return
  }
  try {
    const res = await getDiagnosticsSummary()
    if (res?.summary) {
      unresolvedErrorCount.value = Number(res.summary.unresolved_errors || 0)
    }
  } catch {
    // Ignore badge fetch errors during startup or tests
  }
}

export function useDevMode() {
  return {
    devModeEnabled,
    unresolvedErrorCount,
    refreshErrorBadge,
  }
}
