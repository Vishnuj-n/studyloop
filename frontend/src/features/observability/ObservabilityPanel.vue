<template>
  <article class="panel obs-panel">
    <!-- Toolbar -->
    <div class="obs-toolbar">
      <div class="obs-toolbar-left">
        <button type="button" class="obs-btn primary" :disabled="loading" @click="refreshAll">
          <BaseIcon name="refresh-cw" size="14" />
          <span>{{ loading ? 'Refreshing...' : 'Refresh' }}</span>
        </button>

        <label class="obs-auto-toggle">
          <input v-model="autoRefresh" type="checkbox" />
          <span>Auto (3s)</span>
        </label>

        <button type="button" class="obs-btn" :disabled="runningHealth" @click="handleRunHealthChecks">
          <BaseIcon name="activity" size="14" />
          <span>{{ runningHealth ? 'Checking...' : 'Run Flow Health Checks' }}</span>
        </button>
      </div>

      <div class="obs-toolbar-right">
        <button type="button" class="obs-btn" @click="handleCopyBundle">
          <BaseIcon name="copy" size="14" />
          <span>Copy Bundle</span>
        </button>
        <button type="button" class="obs-btn danger" @click="handleClearMenu">
          <BaseIcon name="trash-2" size="14" />
          <span>Clear All</span>
        </button>
      </div>
    </div>

    <div v-if="statusMessage" class="obs-banner success">{{ statusMessage }}</div>
    <div v-if="errorMessage" class="obs-banner error">{{ errorMessage }}</div>

    <!-- KPI Strip -->
    <div class="obs-kpi-grid">
      <div class="obs-kpi" :class="{ warn: summary.unresolved_errors > 0 }">
        <span class="obs-kpi-label">Unresolved</span>
        <strong class="obs-kpi-value">{{ summary.unresolved_errors }}</strong>
      </div>
      <div class="obs-kpi" :class="{ warn: summary.recurring_errors > 0 }">
        <span class="obs-kpi-label">Recurring</span>
        <strong class="obs-kpi-value">{{ summary.recurring_errors }}</strong>
      </div>
      <div class="obs-kpi" :class="{ warn: summary.rpc_errors > 0 }">
        <span class="obs-kpi-label">RPC Errors</span>
        <strong class="obs-kpi-value">{{ summary.rpc_errors }}</strong>
      </div>
      <div class="obs-kpi" :class="{ warn: summary.failed_flow_audits > 0 }">
        <span class="obs-kpi-label">Failed Audits</span>
        <strong class="obs-kpi-value">{{ summary.failed_flow_audits }}</strong>
      </div>
      <div class="obs-kpi">
        <span class="obs-kpi-label">Last 24h Events</span>
        <strong class="obs-kpi-value">{{ summary.last_24h_count }}</strong>
      </div>
    </div>

    <!-- Sub-tabs -->
    <div class="obs-tabs" role="tablist">
      <button
        type="button"
        class="obs-tab"
        :class="{ active: activeTab === 'issues' }"
        @click="activeTab = 'issues'"
      >
        Recurring Issues ({{ issues.length }})
      </button>
      <button
        type="button"
        class="obs-tab"
        :class="{ active: activeTab === 'audits' }"
        @click="activeTab = 'audits'"
      >
        Flow &amp; DB Audits ({{ audits.length }})
      </button>
      <button
        type="button"
        class="obs-tab"
        :class="{ active: activeTab === 'health' }"
        @click="activeTab = 'health'"
      >
        Health Checks ({{ healthChecks.length }})
      </button>
      <button
        type="button"
        class="obs-tab"
        :class="{ active: activeTab === 'logs' }"
        @click="switchToLogs"
      >
        Log Tail
      </button>
    </div>

    <!-- Recurring Issues View -->
    <section v-show="activeTab === 'issues'" class="obs-section">
      <div class="obs-filter-row">
        <label class="obs-auto-toggle">
          <input v-model="showResolved" type="checkbox" @change="loadIssues" />
          <span>Show resolved</span>
        </label>
        <button type="button" class="obs-link-btn" @click="handleClear('resolved')">
          Clear Resolved
        </button>
      </div>

      <div v-if="issues.length === 0" class="obs-empty">
        No runtime issues recorded{{ showResolved ? '' : ' (unresolved)' }}.
      </div>

      <div v-else class="obs-list">
        <div
          v-for="item in issues"
          :key="item.fingerprint"
          class="obs-card"
          :class="{ resolved: item.resolved, recurring: item.count > 1 }"
        >
          <div class="obs-card-head" @click="toggleExpand(item.fingerprint)">
            <span class="obs-badge" :class="item.level.toLowerCase()">{{ item.level }}</span>
            <span class="obs-source">{{ item.source }}<template v-if="item.component"> / {{ item.component }}</template></span>
            <span v-if="item.count > 1" class="obs-count">{{ item.count }}×</span>
            <span class="obs-time">{{ formatTime(item.last_seen_at) }}</span>
            <button
              type="button"
              class="obs-mini-btn"
              @click.stop="handleToggleResolve(item)"
            >
              {{ item.resolved ? 'Reopen' : 'Resolve' }}
            </button>
          </div>
          <div class="obs-card-msg" @click="toggleExpand(item.fingerprint)">
            {{ item.message }}
          </div>
          <div v-if="expandedId === item.fingerprint" class="obs-card-details">
            <div class="obs-meta-row">
              <span>First seen: {{ formatTime(item.first_seen_at) }}</span>
              <span>Fingerprint: <code>{{ item.fingerprint }}</code></span>
            </div>
            <pre v-if="item.sample_details" class="obs-pre">{{ item.sample_details }}</pre>
            <span v-else class="hint">No additional stack/context captured.</span>
          </div>
        </div>
      </div>
    </section>

    <!-- Flow & DB Audits View -->
    <section v-show="activeTab === 'audits'" class="obs-section">
      <div class="obs-filter-row">
        <label class="obs-auto-toggle">
          <input v-model="failedAuditsOnly" type="checkbox" />
          <span>Failed / warnings only</span>
        </label>
        <button type="button" class="obs-link-btn" @click="handleClear('audits')">
          Clear Audits
        </button>
      </div>

      <div v-if="filteredAudits.length === 0" class="obs-empty">
        No flow audit events match the current filter.
      </div>

      <div v-else class="obs-list">
        <div
          v-for="item in filteredAudits"
          :key="item.fingerprint"
          class="obs-card"
          @click="toggleExpand(item.fingerprint)"
        >
          <div class="obs-card-head">
            <span class="obs-badge" :class="item.level.toLowerCase()">{{ item.level }}</span>
            <span class="obs-source">{{ item.component }}</span>
            <span v-if="item.count > 1" class="obs-count">{{ item.count }}×</span>
            <span class="obs-time">{{ formatTime(item.last_seen_at) }}</span>
          </div>
          <div class="obs-card-msg">{{ item.message }}</div>
          <div v-if="expandedId === item.fingerprint && item.sample_details" class="obs-card-details">
            <pre class="obs-pre">{{ item.sample_details }}</pre>
          </div>
        </div>
      </div>
    </section>

    <!-- Health Checks View -->
    <section v-show="activeTab === 'health'" class="obs-section">
      <div v-if="healthChecks.length === 0" class="obs-empty">
        Click "Run Flow Health Checks" to verify SQLite writes, study queue invariants, flashcards, and quizzes.
      </div>
      <div v-else class="obs-list">
        <div v-for="chk in healthChecks" :key="chk.id" class="obs-card">
          <div class="obs-card-head">
            <span class="obs-badge" :class="chk.status">{{ chk.status.toUpperCase() }}</span>
            <strong class="obs-source">{{ chk.name }}</strong>
          </div>
          <div class="obs-card-msg">{{ chk.message }}</div>
          <pre v-if="chk.details" class="obs-pre">{{ chk.details }}</pre>
        </div>
      </div>
    </section>

    <!-- Log Tail View -->
    <section v-show="activeTab === 'logs'" class="obs-section">
      <div class="obs-filter-row log-controls">
        <select v-model="logFile" class="obs-select" @change="loadLogTail">
          <option value="app.log">app.log</option>
          <option value="queue.log">queue.log</option>
          <option value="rag_engine.log">rag_engine.log</option>
          <option value="llm_prompt.log">llm_prompt.log</option>
        </select>
        <select v-model="logLevelFilter" class="obs-select" @change="loadLogTail">
          <option value="ALL">All Levels</option>
          <option value="ERROR">ERROR</option>
          <option value="WARN">WARN</option>
          <option value="INFO">INFO</option>
          <option value="DEBUG">DEBUG</option>
        </select>
        <input
          v-model="logSearch"
          type="text"
          class="obs-input"
          placeholder="Filter text..."
          @keyup.enter="loadLogTail"
        />
        <button type="button" class="obs-btn" @click="loadLogTail">Load</button>
      </div>
      <div v-if="logLines.length === 0" class="obs-empty">
        No matching lines in {{ logFile }}.
      </div>
      <pre v-else class="obs-log-tail">{{ logLines.join('\n') }}</pre>
    </section>
  </article>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import BaseIcon from '../../components/BaseIcon.vue'
import { useDevMode } from './useDevMode'
import {
  getDiagnosticsSummary,
  listDiagnostics,
  resolveDiagnostic,
  clearDiagnostics,
  tailLogFile,
  runFlowHealthChecks,
  buildDiagnosticBundle,
} from '../../services/appApi'

const props = defineProps({
  active: { type: Boolean, default: false },
})

const { unresolvedErrorCount } = useDevMode()

const activeTab = ref('issues')
const loading = ref(false)
const runningHealth = ref(false)
const autoRefresh = ref(false)
const showResolved = ref(false)
const failedAuditsOnly = ref(false)
const expandedId = ref('')
const statusMessage = ref('')
const errorMessage = ref('')

const summary = ref({
  unresolved_errors: 0,
  recurring_errors: 0,
  rpc_errors: 0,
  failed_flow_audits: 0,
  last_24h_count: 0,
  total_audit_records: 0,
})
const issues = ref([])
const audits = ref([])
const healthChecks = ref([])

const logFile = ref('app.log')
const logLevelFilter = ref('ALL')
const logSearch = ref('')
const logLines = ref([])

let refreshTimer = null

const filteredAudits = computed(() => {
  if (!failedAuditsOnly.value) return audits.value
  return audits.value.filter((a) => a.level === 'WARN' || a.level === 'ERROR')
})

function toggleExpand(id) {
  expandedId.value = expandedId.value === id ? '' : id
}

function formatTime(ms) {
  if (!ms) return '—'
  try {
    return new Date(ms).toLocaleString()
  } catch {
    return String(ms)
  }
}

function setStatus(msg) {
  statusMessage.value = msg
  setTimeout(() => {
    if (statusMessage.value === msg) statusMessage.value = ''
  }, 3000)
}

async function loadSummary() {
  const res = await getDiagnosticsSummary()
  if (res?.error) {
    errorMessage.value = res.error
    return
  }
  if (res?.summary) {
    summary.value = res.summary
    unresolvedErrorCount.value = Number(res.summary.unresolved_errors || 0)
  }
}

async function loadIssues() {
  const res = await listDiagnostics('issues', showResolved.value, 200)
  if (res?.error) {
    errorMessage.value = res.error
    return
  }
  issues.value = Array.isArray(res?.records) ? res.records : []
}

async function loadAudits() {
  const res = await listDiagnostics('flow_audit', true, 150)
  if (res?.error) {
    errorMessage.value = res.error
    return
  }
  audits.value = Array.isArray(res?.records) ? res.records : []
}

async function loadLogTail() {
  errorMessage.value = ''
  const res = await tailLogFile(logFile.value, 200, logLevelFilter.value, logSearch.value)
  if (res?.error) {
    errorMessage.value = res.error
    return
  }
  logLines.value = Array.isArray(res?.lines) ? res.lines : []
}

async function switchToLogs() {
  activeTab.value = 'logs'
  await loadLogTail()
}

async function refreshAll() {
  if (loading.value) return
  loading.value = true
  errorMessage.value = ''
  try {
    await Promise.all([loadSummary(), loadIssues(), loadAudits()])
    if (activeTab.value === 'logs') {
      await loadLogTail()
    }
  } catch (err) {
    errorMessage.value = err?.message || String(err)
  } finally {
    loading.value = false
  }
}

async function handleToggleResolve(item) {
  errorMessage.value = ''
  const res = await resolveDiagnostic(item.fingerprint, !item.resolved)
  if (res?.error) {
    errorMessage.value = res.error
    return
  }
  await Promise.all([loadSummary(), loadIssues()])
}

async function handleClear(mode) {
  errorMessage.value = ''
  const res = await clearDiagnostics(mode)
  if (res?.error) {
    errorMessage.value = res.error
    return
  }
  setStatus(`Cleared ${mode} diagnostics.`)
  await refreshAll()
}

async function handleClearMenu() {
  await handleClear('all')
}

async function handleRunHealthChecks() {
  if (runningHealth.value) return
  runningHealth.value = true
  errorMessage.value = ''
  try {
    const res = await runFlowHealthChecks()
    if (res?.error) {
      errorMessage.value = res.error
      return
    }
    healthChecks.value = Array.isArray(res?.checks) ? res.checks : []
    activeTab.value = 'health'
    setStatus('Flow health checks completed.')
  } finally {
    runningHealth.value = false
  }
}

async function handleCopyBundle() {
  errorMessage.value = ''
  const res = await buildDiagnosticBundle()
  if (res?.error) {
    errorMessage.value = res.error
    return
  }
  try {
    await navigator.clipboard.writeText(res?.json || '{}')
    setStatus('Diagnostic bundle copied to clipboard.')
  } catch (err) {
    errorMessage.value = 'Clipboard copy failed: ' + (err?.message || String(err))
  }
}

function syncAutoRefresh() {
  if (refreshTimer) {
    clearInterval(refreshTimer)
    refreshTimer = null
  }
  if (autoRefresh.value && props.active) {
    refreshTimer = setInterval(() => {
      refreshAll()
    }, 3000)
  }
}

watch(() => props.active, (isActive) => {
  if (isActive) {
    refreshAll()
  }
  syncAutoRefresh()
})

watch(autoRefresh, syncAutoRefresh)

onMounted(() => {
  if (props.active) {
    refreshAll()
  } else {
    loadSummary()
  }
})

onUnmounted(() => {
  if (refreshTimer) {
    clearInterval(refreshTimer)
    refreshTimer = null
  }
})
</script>

<style scoped>
.obs-panel {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.obs-toolbar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.obs-toolbar-left,
.obs-toolbar-right {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.obs-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 7px 12px;
  border-radius: 8px;
  border: 1px solid var(--outline-variant);
  background: var(--surface-container-low);
  color: var(--on-surface);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}

.obs-btn:hover:not(:disabled) {
  background: var(--surface-container-highest);
}

.obs-btn.primary {
  background: color-mix(in srgb, var(--primary) 14%, transparent);
  color: var(--primary);
}

.obs-btn.danger {
  color: #ef4444;
}

.obs-auto-toggle {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--muted-text);
  cursor: pointer;
}

.obs-banner {
  padding: 8px 12px;
  border-radius: 8px;
  font-size: 12px;
  border: 1px solid var(--outline-variant);
}

.obs-banner.success {
  background: rgba(16, 185, 129, 0.12);
  color: #10b981;
}

.obs-banner.error {
  background: rgba(239, 68, 68, 0.12);
  color: #ef4444;
}

.obs-kpi-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(120px, 1fr));
  gap: 10px;
}

.obs-kpi {
  padding: 12px;
  border-radius: 10px;
  background: var(--surface-container-low);
  border: 1px solid var(--outline-variant);
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.obs-kpi.warn {
  border-color: rgba(239, 68, 68, 0.45);
}

.obs-kpi-label {
  font-size: 11px;
  color: var(--muted-text);
  text-transform: uppercase;
  letter-spacing: 0.04em;
}

.obs-kpi-value {
  font-size: 20px;
  font-weight: 700;
  color: var(--on-surface);
}

.obs-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  border-bottom: 1px solid var(--outline-variant);
  padding-bottom: 8px;
}

.obs-tab {
  padding: 6px 12px;
  border-radius: 8px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--muted-text);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}

.obs-tab.active {
  background: color-mix(in srgb, var(--primary) 12%, transparent);
  border-color: var(--outline-variant);
  color: var(--primary);
}

.obs-section {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.obs-filter-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.log-controls {
  justify-content: flex-start;
}

.obs-select,
.obs-input {
  padding: 6px 10px;
  border-radius: 8px;
  border: 1px solid var(--outline-variant);
  background: var(--surface-container-lowest);
  color: var(--on-surface);
  font-size: 12px;
}

.obs-input {
  flex: 1;
  min-width: 160px;
}

.obs-link-btn {
  background: none;
  border: none;
  color: var(--primary);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}

.obs-empty {
  padding: 20px;
  text-align: center;
  color: var(--muted-text);
  background: var(--surface-container-low);
  border-radius: 10px;
  border: 1px dashed var(--outline-variant);
  font-size: 13px;
}

.obs-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.obs-card {
  padding: 10px 12px;
  border-radius: 10px;
  border: 1px solid var(--outline-variant);
  background: var(--surface-container-lowest);
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.obs-card.resolved {
  opacity: 0.65;
}

.obs-card.recurring {
  border-left: 3px solid #ef4444;
}

.obs-card-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  cursor: pointer;
}

.obs-badge {
  padding: 2px 7px;
  border-radius: 5px;
  font-size: 10px;
  font-weight: 700;
  text-transform: uppercase;
}

.obs-badge.error,
.obs-badge.fail {
  background: rgba(239, 68, 68, 0.16);
  color: #ef4444;
}

.obs-badge.warn {
  background: rgba(245, 158, 11, 0.16);
  color: #f59e0b;
}

.obs-badge.info,
.obs-badge.pass {
  background: rgba(16, 185, 129, 0.16);
  color: #10b981;
}

.obs-source {
  font-size: 12px;
  font-weight: 600;
  color: var(--on-surface);
}

.obs-count {
  padding: 1px 6px;
  border-radius: 999px;
  background: rgba(239, 68, 68, 0.14);
  color: #ef4444;
  font-size: 11px;
  font-weight: 700;
}

.obs-time {
  margin-left: auto;
  font-size: 11px;
  color: var(--muted-text);
}

.obs-mini-btn {
  padding: 3px 8px;
  border-radius: 6px;
  border: 1px solid var(--outline-variant);
  background: var(--surface-container-low);
  color: var(--on-surface);
  font-size: 11px;
  cursor: pointer;
}

.obs-card-msg {
  font-size: 13px;
  color: var(--on-surface);
  word-break: break-word;
  cursor: pointer;
}

.obs-card-details {
  padding-top: 6px;
  border-top: 1px solid var(--outline-variant);
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.obs-meta-row {
  display: flex;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 11px;
  color: var(--muted-text);
}

.obs-pre,
.obs-log-tail {
  margin: 0;
  padding: 10px;
  border-radius: 8px;
  background: var(--surface-container-low);
  color: var(--on-surface);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11px;
  line-height: 1.45;
  overflow-x: auto;
  max-height: 360px;
  white-space: pre-wrap;
  word-break: break-word;
}
</style>
