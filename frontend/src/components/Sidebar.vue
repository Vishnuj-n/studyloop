<template>
  <aside class="sidebar">
    <div>
      <div class="brand">
        <div class="brand-mark">S</div>
        <div>
          <p class="brand-title">The StudyLoop</p>
        </div>
      </div>

      <!-- Compact Gamification Pill (Option 1: Two-Line Stacked) -->
      <RouterLink to="/rewards" class="gamification-sidebar-pill" title="View Rewards & Progression">
        <div v-if="!gamificationError" class="pill-top-row">
          <span class="pill-level-chip">LVL {{ gamification.level || 1 }}</span>
          <span class="pill-xp-text">{{ gamification.total_xp || 0 }} XP</span>
        </div>
        <span class="pill-title">{{ gamificationError ? 'Progression Unavailable' : gamification.current_title }}</span>
        <div v-if="!gamificationError" class="pill-xp-bar">
          <div class="pill-xp-fill" :style="{ width: xpPercent + '%' }"></div>
        </div>
      </RouterLink>

      <nav class="menu">
        <RouterLink v-for="item in topItems" :key="item.to" :to="item.to" class="menu-item">
          <BaseIcon :name="item.icon" size="18" class="menu-icon" aria-hidden="true" />
          <span class="menu-label">{{ item.label }}</span>
          <span
            v-if="item.to === '/rewards' && pendingChestsCount > 0"
            class="unopened-chests-badge"
            title="Unopened mystery chests waiting in vault"
          >
            <BaseIcon name="gift" size="14" /> {{ pendingChestsCount }}
          </span>
        </RouterLink>
      </nav>
    </div>

    <div class="bottom-actions">
      <!-- Lightweight Pomodoro Focus Widget -->
      <PomodoroWidget />

      <button
        v-if="isCloudAccount"
        class="sync-link"
        :class="{ 'sync-success': syncState === 'success', 'sync-error': syncState === 'error' }"
        type="button"
        :disabled="syncing"
        title="Sync with Cloud"
        @click="handleSync"
      >
        <BaseIcon :name="syncIconName" size="16" class="menu-icon" />
        <span>{{ syncLabel }}</span>
      </button>
      <RouterLink to="/settings" class="menu-item bottom-item">
        <BaseIcon name="settings" size="18" class="menu-icon" aria-hidden="true" />
        <span class="menu-label">Settings</span>
        <span
          v-if="devModeEnabled && unresolvedErrorCount > 0"
          class="obs-sidebar-badge"
          :title="`${unresolvedErrorCount} unresolved runtime issues — open Settings → Observability`"
        >
          {{ unresolvedErrorCount > 99 ? '99+' : unresolvedErrorCount }}
        </span>
      </RouterLink>
    </div>
  </aside>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { triggerCloudSync, getUserSettings, getGamificationState } from '../services/appApi'
import { useDevMode } from '../features/observability/useDevMode'
import BaseIcon from './BaseIcon.vue'
import PomodoroWidget from './PomodoroWidget.vue'

const {
  devModeEnabled,
  unresolvedErrorCount,
  startErrorBadgePolling,
  stopErrorBadgePolling,
} = useDevMode()

const gamification = ref({
  level: 1,
  current_title: 'The Apprentice I',
  total_xp: 0,
  next_title_xp: 1500,
  current_title_min_xp: 0,
})

const xpPercent = computed(() => {
  const min = gamification.value.current_title_min_xp || 0
  const max = gamification.value.next_title_xp || 500
  const cur = gamification.value.total_xp || 0
  if (cur >= max) return 100
  const range = max - min
  if (range <= 0) return 100
  return Math.min(100, Math.max(0, Math.round(((cur - min) / range) * 100)))
})

const syncing = ref(false)
const syncState = ref('idle')
const isCloudAccount = ref(false)
let syncTimer = null

const syncIconName = computed(() => {
  if (syncState.value === 'syncing') return 'refresh'
  if (syncState.value === 'success') return 'check'
  if (syncState.value === 'error') return 'alert-triangle'
  return 'cloud'
})

const syncLabel = computed(() => {
  if (syncState.value === 'syncing') return 'Syncing...'
  if (syncState.value === 'success') return 'Sync successful'
  if (syncState.value === 'error') return 'Sync failed'
  return 'Sync Cloud'
})

async function checkCloudAccount() {
  const s = await getUserSettings().catch(() => null)
  isCloudAccount.value = !!(s?.cloud_api_token || s?.classroom_code)
}

async function handleSync() {
  if (syncing.value) return
  if (syncTimer) {
    clearTimeout(syncTimer)
    syncTimer = null
  }
  syncing.value = true
  syncState.value = 'syncing'
  try {
    const res = await triggerCloudSync()
    if (res?.error) {
      console.warn('[SIDEBAR] Cloud sync error:', res.error)
      syncState.value = 'error'
    } else {
      console.log('[SIDEBAR] Cloud sync completed successfully')
      syncState.value = 'success'
    }
  } catch (err) {
    console.warn('[SIDEBAR] Cloud sync exception:', err)
    syncState.value = 'error'
  } finally {
    syncing.value = false
    syncTimer = setTimeout(() => {
      syncState.value = 'idle'
      syncTimer = null
    }, 4000)
  }
}

const pendingChestsCount = ref(0)
const gamificationError = ref(false)

async function loadGamification() {
  try {
    const res = await getGamificationState()
    if (res?.profile) {
      gamification.value = res.profile
      gamificationError.value = false
    }
    if (Array.isArray(res?.pending_chests)) {
      pendingChestsCount.value = res.pending_chests.length
    } else {
      pendingChestsCount.value = 0
    }
  } catch (err) {
    console.warn('[SIDEBAR] Failed to load gamification profile:', err)
    gamificationError.value = true
  }
}

onMounted(() => {
  checkCloudAccount()
  loadGamification()
  startErrorBadgePolling()
  window.addEventListener('settings-updated', checkCloudAccount)
  window.addEventListener('gamification-updated', loadGamification)
})

watch(devModeEnabled, (enabled) => {
  if (enabled) {
    startErrorBadgePolling()
  } else {
    stopErrorBadgePolling()
  }
})

onUnmounted(() => {
  stopErrorBadgePolling()
  window.removeEventListener('settings-updated', checkCloudAccount)
  window.removeEventListener('gamification-updated', loadGamification)
  if (syncTimer) {
    clearTimeout(syncTimer)
    syncTimer = null
  }
})

const topItems = [
  { to: '/dashboard', label: 'Dashboard', icon: 'grid' },
  { to: '/reader', label: 'Reader', icon: 'book' },
  { to: '/notes', label: 'Notes', icon: 'file-text' },
  { to: '/notebooks', label: 'Notebooks', icon: 'folder' },
  { to: '/quiz', label: 'Quiz', icon: 'puzzle' },
  { to: '/flashcards', label: 'Flashcards', icon: 'cards' },
  { to: '/examiner', label: 'Examiner', icon: 'edit' },
  { to: '/tutor', label: 'Tutor', icon: 'chat' },
  { to: '/rewards', label: 'Rewards', icon: 'sparkles' },
  { to: '/extensions', label: 'Extensions', icon: 'wrench' },
]
</script>

<style scoped>
.sidebar {
  width: 248px;
  min-width: 248px;
  background: var(--surface-container);
  padding: 24px 16px 24px;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  gap: 24px;
}

.brand {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 4px 8px;
}

.brand-mark {
  width: 28px;
  height: 28px;
  border-radius: 8px;
  background: linear-gradient(15deg, var(--primary-dim), var(--primary));
  color: var(--on-primary);
  display: grid;
  place-items: center;
  font-family: 'Manrope', sans-serif;
  font-weight: 700;
}

.brand-title {
  margin: 0;
  font-family: 'Manrope', sans-serif;
  font-size: 20px;
  letter-spacing: -0.02em;
  font-weight: 700;
  color: var(--on-surface);
}

.gamification-sidebar-pill {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin-top: 14px;
  padding: 9px 12px;
  background: color-mix(in srgb, var(--on-surface) 3%, transparent);
  border: 1px solid var(--outline-variant);
  border-radius: 10px;
  text-decoration: none;
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.08);
  transition: transform 0.2s cubic-bezier(0.16, 1, 0.3, 1),
              background-color 0.2s ease,
              border-color 0.2s ease,
              box-shadow 0.2s ease;
}

.gamification-sidebar-pill:hover {
  background: var(--surface-container-low);
  border-color: color-mix(in srgb, var(--primary) 50%, var(--outline-variant));
  transform: translateY(-1.5px);
  box-shadow: 0 6px 16px rgba(0, 0, 0, 0.16);
}

.pill-top-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.pill-level-chip {
  font-size: 10px;
  font-weight: 800;
  letter-spacing: 0.05em;
  padding: 1.5px 7px;
  border-radius: 6px;
  background: color-mix(in srgb, var(--primary) 20%, transparent);
  border: 1px solid var(--outline-variant);
  color: var(--primary, #38bdf8);
  line-height: 1.2;
}

.pill-xp-text {
  font-size: 11px;
  font-weight: 600;
  color: var(--muted-text);
}

.pill-title {
  font-size: 13px;
  font-weight: 700;
  color: var(--on-surface);
  letter-spacing: 0.01em;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.pill-xp-bar {
  height: 4px;
  background: var(--outline-variant);
  border-radius: 999px;
  overflow: hidden;
  margin-top: 1px;
}

.pill-xp-fill {
  height: 100%;
  background: linear-gradient(90deg, var(--primary-dim), var(--primary));
  transition: width 0.3s ease;
}

.menu {
  margin-top: 20px;
  display: grid;
  gap: 6px;
}

.menu-item {
  display: flex;
  align-items: center;
  gap: 9px;
  border-radius: 12px;
  text-decoration: none;
  color: var(--on-surface);
  padding: 11px 12px;
  font-size: 15px;
  font-weight: 500;
  background: transparent;
  transition:
    background-color 0.2s cubic-bezier(0.16, 1, 0.3, 1),
    color 0.2s cubic-bezier(0.16, 1, 0.3, 1),
    transform 0.2s cubic-bezier(0.16, 1, 0.3, 1);
}

.menu-icon {
  width: 18px;
  min-width: 18px;
  text-align: center;
  color: color-mix(in srgb, var(--muted-text) 65%, var(--on-surface));
  font-size: 12px;
  line-height: 1;
}

.menu-label {
  flex: 1;
}

.unopened-chests-badge {
  font-size: 11px;
  font-weight: 700;
  padding: 2px 7px;
  border-radius: 999px;
  background: color-mix(in srgb, #d97706 15%, var(--surface-container-low));
  color: #b45309;
  border: 1px solid var(--outline-variant);
  box-shadow: 0 0 6px 1px rgba(251, 191, 36, 0.2);
  animation: chest-pulse 2.4s infinite ease-in-out;
  display: inline-flex;
  align-items: center;
  gap: 3px;
  line-height: 1.2;
}

@keyframes chest-pulse {
  0%, 100% {
    transform: scale(1);
    opacity: 1;
  }
  50% {
    transform: scale(1.05);
    opacity: 0.85;
  }
}

.menu-item:hover {
  background: var(--surface-container-low);
  transform: translateX(4px);
}

.menu-item.router-link-active {
  background: var(--surface-container-lowest);
  color: var(--primary);
}

.menu-item.router-link-active .menu-icon {
  color: var(--primary);
}

.bottom-actions {
  display: grid;
  gap: 10px;
}

.sync-link {
  display: flex;
  align-items: center;
  gap: 9px;
  border: 1px solid var(--outline-variant);
  border-radius: 12px;
  background: var(--surface-container-low);
  color: var(--on-surface);
  font-size: 14px;
  font-weight: 500;
  padding: 10px 12px;
  cursor: pointer;
  transition: all 0.2s cubic-bezier(0.16, 1, 0.3, 1);
  width: 100%;
}

.sync-link:hover:not(:disabled) {
  background: var(--surface-container-highest);
  color: var(--primary);
  border-color: var(--primary);
}

.sync-link.sync-success {
  color: #10b981;
  border-color: rgba(16, 185, 129, 0.4);
  background: color-mix(in srgb, #10b981 12%, var(--surface-container-low));
}

.sync-link.sync-success .menu-icon {
  color: #10b981;
}

.sync-link.sync-error {
  color: #ef4444;
  border-color: rgba(239, 68, 68, 0.4);
  background: color-mix(in srgb, #ef4444 12%, var(--surface-container-low));
}

.sync-link.sync-error .menu-icon {
  color: #ef4444;
}

.sync-link:disabled {
  opacity: 0.6;
  cursor: wait;
}

.bottom-item {
  color: var(--muted-text);
}

.obs-sidebar-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  border-radius: 999px;
  background: rgba(239, 68, 68, 0.16);
  color: #ef4444;
  font-size: 10px;
  font-weight: 700;
  line-height: 1;
}

@media (max-width: 960px) {
  .sidebar {
    width: 100%;
    min-width: 0;
    border-radius: 0;
    padding: 16px;
    gap: 16px;
  }

  .menu {
    margin-top: 16px;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .bottom-actions {
    grid-template-columns: repeat(3, minmax(0, 1fr));
    align-items: center;
  }

  .sync-link,
  .bottom-item {
    text-align: center;
  }
}
</style>
