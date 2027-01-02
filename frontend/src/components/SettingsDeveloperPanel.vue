<template>
  <article class="panel form-grid">
    <!-- Master Developer Mode Toggle -->
    <div class="dev-toggle-card" style="display: flex; align-items: center; justify-content: space-between;">
      <SettingsToggle
        v-model="devModeEnabled"
        title="Enable Developer Mode"
        hint="Unlocks raw queue inspection, page range diagnostics, and system log details."
      />
      <span class="global-badge" style="margin-right: 12px;"><BaseIcon name="globe" size="12" /> Global</span>
    </div>

    <!-- Developer Tools & History Panel -->
    <div v-if="devModeEnabled" class="dev-content-box animate-fade-in">
      <!-- Log Level Configuration Card -->
      <div class="dev-card">
        <div class="dev-card-header">
          <div>
            <h4>Diagnostic Log Level</h4>
            <p class="hint">Control the threshold of log detail recorded to <code>app.log</code>, <code>queue.log</code>, and <code>rag_engine.log</code>.</p>
          </div>
          <div class="log-level-selector-wrapper">
            <select
              v-model="selectedLogLevel"
              class="log-level-select"
              :disabled="savingLogLevel"
              @change="handleLogLevelChange"
            >
              <option value="DEBUG">DEBUG (Verbose / Deep Traces)</option>
              <option value="INFO">INFO (Default / Balanced)</option>
              <option value="WARN">WARN (Warnings & Errors Only)</option>
              <option value="ERROR">ERROR (Errors Only / Quiet)</option>
            </select>
          </div>
        </div>
        <div class="log-level-note">
          <span v-if="selectedLogLevel === 'DEBUG'" class="level-desc">
            <BaseIcon name="info" size="12" /> Verbose mode captures full reading estimates, RAG retrieval traces, IPC events, and subtopic scoring.
          </span>
          <span v-else-if="selectedLogLevel === 'INFO'" class="level-desc">
            <BaseIcon name="info" size="12" /> Standard production mode: logs user milestones, queue transitions, and health audits.
          </span>
          <span v-else class="level-desc">
            <BaseIcon name="alert-triangle" size="12" /> High-filter mode: minimizes log writes to actionable warnings or exceptions.
          </span>
        </div>
      </div>

      <!-- LLM Prompt Logging Toggle Card -->
      <div class="dev-toggle-card">
        <SettingsToggle
          v-model="llmPromptLogEnabled"
          title="Enable LLM Prompt Logging"
          hint="Appends raw LLM prompt inputs and model parameters to logs/llm_prompt.log in real time."
        />
      </div>

      <!-- Quick Developer Actions Card -->
      <div class="dev-actions-card">
        <div class="actions-header">
          <h4>Developer Shortcuts</h4>
          <p class="hint">Open SQLite database directory (dev_data / %APPDATA%) or logs folder in File Explorer.</p>
        </div>
        <div class="actions-buttons">
          <button type="button" class="action-btn" @click="handleOpenDataDir('')">
            <BaseIcon name="folder" size="14" />
            <span>Open Data Directory</span>
          </button>
          <button type="button" class="action-btn secondary" @click="handleOpenDataDir('logs')">
            <BaseIcon name="folder" size="14" />
            <span>Open Logs Directory</span>
          </button>
          <button type="button" class="action-btn" @click="emit('open-observability')">
            <BaseIcon name="activity" size="14" />
            <span>Open Observability</span>
          </button>
        </div>
      </div>



      <div class="section-title-row">
        <div>
          <h3>Reading Queue &amp; Task History</h3>
          <p class="hint">
            Inspect historical reading sessions, bound page ranges, and state anomalies across textbooks.
          </p>
        </div>
        <button
          type="button"
          class="refresh-btn"
          :disabled="loading"
          @click="resetAndFetch"
        >
          {{ loading ? 'Refreshing...' : 'Refresh Logs' }}
        </button>
      </div>

      <!-- Error alert -->
      <div v-if="error" class="error-banner">
        {{ error }}
      </div>

      <!-- Success alert -->
      <div v-if="successMessage" class="success-banner">
        {{ successMessage }}
      </div>


      <!-- Reading Logs Table -->
      <div class="logs-table-container">
        <table class="logs-table">
          <thead>
            <tr>
              <th>Status</th>
              <th>Notebook / Topic</th>
              <th>Type</th>
              <th>Page Range</th>
              <th>Cursor</th>
              <th>Diagnostics</th>
              <th>Actions</th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="logs.length === 0 && !loading">
              <td colspan="7" class="empty-state">
                No reading history tasks found in database.
              </td>
            </tr>

            <tr
              v-for="log in logs"
              :key="log.task_id"
              :class="{ 'anomaly-row': log.has_anomaly }"
            >
              <td>
                <span :class="['status-badge', log.status.toLowerCase()]">
                  {{ log.status }}
                </span>
              </td>
              <td class="topic-col">
                <div class="notebook-title">{{ log.notebook_title }}</div>
                <div class="topic-title">{{ log.topic_title }}</div>
              </td>
              <td>
                <span class="type-tag">{{ log.task_type }}</span>
              </td>
              <td class="page-range">
                <strong>P. {{ log.start_page }} – {{ log.end_page }}</strong>
              </td>
              <td class="page-cursor">
                <span>P. {{ log.current_page }}</span>
              </td>
              <td>
                <span v-if="log.has_anomaly" class="anomaly-tag" :title="log.anomaly_reason">
                  <BaseIcon name="alert-triangle" size="12" />
                  <span>{{ log.anomaly_reason }}</span>
                </span>
                <span v-else class="ok-tag">
                  <BaseIcon name="check" size="12" />
                  <span>Valid Bounds</span>
                </span>
              </td>
              <td>
                <button
                  v-if="log.status === 'COMPLETED'"
                  type="button"
                  class="action-btn secondary"
                  style="padding: 4px 8px; font-size: 11px;"
                  :disabled="revertingId === log.task_id"
                  title="Revert session back to active and restore topic cursor"
                  @click="handleRevertSession(log.task_id)"
                >
                  <BaseIcon name="rotate-ccw" size="12" />
                  <span>{{ revertingId === log.task_id ? 'Reverting...' : 'Revert' }}</span>
                </button>
                <span v-else class="action-na">—</span>
              </td>

            </tr>
          </tbody>
        </table>
      </div>


      <!-- Footer Pagination / Load More -->
      <div class="table-footer">
        <span class="count-info">
          Showing {{ logs.length }} of {{ totalCount }} sessions
        </span>
        <button
          v-if="hasMore"
          type="button"
          class="load-more-btn"
          :disabled="loading"
          @click="fetchMore"
        >
          {{ loading ? 'Loading...' : 'Load More (50 Older Sessions)' }}
        </button>
      </div>
    </div>
  </article>
</template>

<script setup>
import { ref, onMounted, watch } from 'vue'
import BaseIcon from './BaseIcon.vue'
import SettingsToggle from './SettingsToggle.vue'
import { useDialog } from '../composables/useDialog'
import { useDevMode } from '../features/observability/useDevMode'
import {
  getReadingTaskHistory,
  getLLMPromptLogging,
  setLLMPromptLogging,
  getLogLevel,
  setLogLevel,
  openDataDirectory,
  revertReadingTaskSession,
} from '../services/appApi'

const emit = defineEmits(['open-observability'])

const { confirm: confirmDialog } = useDialog()
const { devModeEnabled } = useDevMode()
const llmPromptLogEnabled = ref(false)
const selectedLogLevel = ref('INFO')
const savingLogLevel = ref(false)
const logs = ref([])
const totalCount = ref(0)
const hasMore = ref(false)
const offset = ref(0)
const limit = 50
const loading = ref(false)
const revertingId = ref('')
const error = ref('')
const successMessage = ref('')
const userInteractedLogLevel = ref(false)

async function handleLogLevelChange() {
  if (savingLogLevel.value) return
  userInteractedLogLevel.value = true
  savingLogLevel.value = true
  error.value = ''
  successMessage.value = ''
  try {
    const res = await setLogLevel(selectedLogLevel.value)
    if (res?.error) {
      error.value = res.error
      try {
        const activeLvl = await getLogLevel()
        if (activeLvl) selectedLogLevel.value = activeLvl
      } catch (restoreErr) {
        console.warn('Failed to restore active log level:', restoreErr)
      }
    } else {
      successMessage.value = `Log level set to ${selectedLogLevel.value}`
      setTimeout(() => {
        if (successMessage.value.startsWith('Log level set to')) {
          successMessage.value = ''
        }
      }, 3000)
    }
  } catch (err) {
    console.error('Failed to change log level:', err)
    error.value = err.message || 'Failed to update log level'
    try {
      const activeLvl = await getLogLevel()
      if (activeLvl) selectedLogLevel.value = activeLvl
    } catch (restoreErr) {
      console.warn('Failed to restore active log level:', restoreErr)
    }
  } finally {
    savingLogLevel.value = false
  }
}

async function handleRevertSession(taskID) {
  if (!taskID || revertingId.value) return
  const confirmed = await confirmDialog({
    title: 'Revert Reading Session',
    message:
      'Are you sure you want to revert this completed reading session? This will restore the task back to ACTIVE and reset the topic cursor.',
    confirmText: 'Revert Session',
    cancelText: 'Cancel',
    type: 'warning',
  })
  if (!confirmed) return

  revertingId.value = taskID
  error.value = ''
  successMessage.value = ''
  try {
    const res = await revertReadingTaskSession(taskID)
    if (res?.error) {
      error.value = res.error
    } else {
      successMessage.value = res?.message || 'Session successfully reverted.'
      await resetAndFetch()
    }
  } catch (err) {
    console.error('Failed reverting reading session:', err)
    error.value = err.message || 'Failed to revert session'
  } finally {
    revertingId.value = ''
  }
}


async function handleOpenDataDir(subDir = '') {
  error.value = ''
  const res = await openDataDirectory(subDir)
  if (res?.error) {
    error.value = res.error
  }
}

onMounted(async () => {
  if (devModeEnabled.value) {
    resetAndFetch()
  }
  try {
    llmPromptLogEnabled.value = await getLLMPromptLogging()
  } catch (err) {
    console.warn('Failed fetching LLM prompt logging status:', err)
  }
  try {
    const lvl = await getLogLevel()
    if (lvl && !userInteractedLogLevel.value) selectedLogLevel.value = lvl
  } catch (err) {
    console.warn('Failed fetching log level:', err)
  }
})

watch(llmPromptLogEnabled, async (newVal) => {
  try {
    const updated = await setLLMPromptLogging(newVal)
    if (typeof updated === 'boolean') {
      llmPromptLogEnabled.value = updated
    }
  } catch (err) {
    console.warn('Failed setting LLM prompt logging:', err)
  }
})

watch(devModeEnabled, (newVal) => {
  if (newVal) {
    if (logs.value.length === 0) resetAndFetch()
  }
})

async function resetAndFetch() {
  offset.value = 0
  logs.value = []
  await fetchLogs()
}

async function fetchLogs() {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    const res = await getReadingTaskHistory('', limit, offset.value)
    if (res.error) {
      error.value = res.error
      return
    }
    if (Array.isArray(res.records)) {
      if (offset.value === 0) {
        logs.value = res.records
      } else {
        logs.value = [...logs.value, ...res.records]
      }
    }
    totalCount.value = res.total_count || 0
    hasMore.value = Boolean(res.has_more)
  } catch (err) {
    console.error('Failed loading reading history:', err)
    error.value = err.message || 'Failed to fetch reading logs'
  } finally {
    loading.value = false
  }
}

async function fetchMore() {
  if (!hasMore.value || loading.value) return
  offset.value += limit
  await fetchLogs()
}
</script>

<style scoped>
.dev-card {
  padding: 16px;
  background: var(--surface-container-low);
  border: 1px solid var(--outline-variant);
  border-radius: 12px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.dev-card-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 16px;
  flex-wrap: wrap;
}

.dev-card-header h4 {
  margin: 0 0 2px;
  font-size: 14px;
  font-family: 'Manrope', sans-serif;
  color: var(--on-surface);
}

.log-level-selector-wrapper {
  display: flex;
  align-items: center;
}

.log-level-select {
  padding: 8px 12px;
  border-radius: 8px;
  border: 1px solid var(--outline-variant);
  background: var(--surface-container-lowest);
  color: var(--on-surface);
  font-size: 12px;
  font-weight: 600;
  outline: none;
  cursor: pointer;
  transition: border-color 0.15s ease;
}

.log-level-select:focus {
  border-color: var(--primary);
}

.log-level-note {
  display: flex;
  align-items: center;
  font-size: 12px;
  color: var(--muted-text);
  line-height: 1.4;
}

.level-desc {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.dev-toggle-card {
  padding: 16px;
  background: var(--surface-container-low);
  border: 1px solid var(--outline-variant);
  border-radius: 12px;
}

.dev-actions-card {
  padding: 16px;
  background: var(--surface-container-low);
  border: 1px solid var(--outline-variant);
  border-radius: 12px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.actions-header h4 {
  margin: 0 0 2px;
  font-size: 14px;
  font-family: 'Manrope', sans-serif;
}

.actions-buttons {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}

.action-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 8px 14px;
  border-radius: 8px;
  border: 1px solid var(--outline-variant);
  background: color-mix(in srgb, var(--primary) 12%, transparent);
  color: var(--primary);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.15s ease;
}

.action-btn:hover {
  background: var(--primary);
  color: #ffffff;
}

.action-btn.secondary {
  border-color: var(--outline-variant);
  background: var(--surface-container-low);
  color: var(--on-surface);
}

.action-btn.secondary:hover {
  background: var(--surface-container-highest);
  color: var(--primary);
}

.dev-content-box {
  display: flex;
  flex-direction: column;
  gap: 16px;
  margin-top: 12px;
  padding-top: 16px;
  border-top: 1px solid var(--outline-variant);
}

.section-title-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.section-title-row h3 {
  margin: 0 0 2px;
  font-size: 16px;
  font-family: 'Manrope', sans-serif;
}

.refresh-btn {
  padding: 8px 14px;
  border-radius: 8px;
  border: 1px solid var(--outline-variant);
  background: var(--surface-container-low);
  color: var(--on-surface);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.15s ease;
}

.refresh-btn:hover:not(:disabled) {
  background: var(--surface-container-highest);
  color: var(--primary);
}

.error-banner {
  padding: 10px 14px;
  background: rgba(239, 68, 68, 0.1);
  border: 1px solid var(--outline-variant);
  color: #ef4444;
  border-radius: 8px;
  font-size: 13px;
}

.logs-table-container {
  overflow-x: auto;
  border: 1px solid var(--outline-variant);
  border-radius: 10px;
  background: var(--surface-container-lowest);
}

.logs-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
  text-align: left;
}

.logs-table th {
  background: var(--surface-container-low);
  padding: 10px 14px;
  font-weight: 700;
  font-size: 11px;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--muted-text);
  border-bottom: 1px solid var(--outline-variant);
}

.logs-table td {
  padding: 12px 14px;
  border-bottom: 1px solid var(--outline-variant);
  vertical-align: middle;
}

.logs-table tr:last-child td {
  border-bottom: none;
}

.anomaly-row {
  background: rgba(239, 68, 68, 0.04);
}

.status-badge {
  display: inline-block;
  padding: 3px 8px;
  border-radius: 6px;
  font-size: 10px;
  font-weight: 700;
  letter-spacing: 0.04em;
  text-transform: uppercase;
}

.status-badge.completed {
  background: rgba(16, 185, 129, 0.15);
  color: #10b981;
}

.status-badge.active {
  background: rgba(59, 130, 246, 0.15);
  color: #3b82f6;
}

.status-badge.pending {
  background: rgba(245, 158, 11, 0.15);
  color: #f59e0b;
}

.status-badge.skipped {
  background: rgba(156, 163, 175, 0.15);
  color: #9ca3af;
}

.notebook-title {
  font-weight: 600;
  color: var(--on-surface);
}

.topic-title {
  font-size: 11px;
  color: var(--muted-text);
  margin-top: 2px;
}

.type-tag {
  font-size: 11px;
  font-family: monospace;
  background: var(--surface-container);
  padding: 2px 6px;
  border-radius: 4px;
}

.anomaly-tag {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: #ef4444;
  font-size: 11px;
  font-weight: 600;
}

.ok-tag {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: #10b981;
  font-size: 11px;
}

.empty-state {
  text-align: center;
  padding: 24px;
  color: var(--muted-text);
}

.table-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 8px 4px 0;
}

.count-info {
  font-size: 12px;
  color: var(--muted-text);
}

.load-more-btn {
  padding: 8px 16px;
  border-radius: 8px;
  border: 1px solid var(--outline-variant);
  background: color-mix(in srgb, var(--primary) 10%, transparent);
  color: var(--primary);
  font-size: 12px;
  font-weight: 700;
  cursor: pointer;
  transition: all 0.15s ease;
}

.load-more-btn:hover:not(:disabled) {
  background: var(--primary);
  color: #ffffff;
}

.load-more-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.success-banner {
  padding: 10px 14px;
  background: rgba(16, 185, 129, 0.12);
  border: 1px solid var(--outline-variant);
  color: #10b981;
  border-radius: 8px;
  font-size: 13px;
}

.action-na {
  color: var(--muted-text);
  font-size: 12px;
}
</style>

