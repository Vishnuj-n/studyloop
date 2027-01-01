<template>
  <section class="remediation-panel">
    <!-- Real per-chapter accuracy bars (only for multi-chapter exams) -->
    <div v-if="clusters.length > 1" class="chapter-overview">
      <div class="chapter-overview__header">
        <h3 class="section-heading">Chapter Accuracy</h3>
        <span class="chapter-overview__count">
          {{ masteredClusters.length }}/{{ clusters.length }} Mastered
        </span>
      </div>

      <div class="chapter-bars">
        <div
          v-for="cluster in clusters"
          :key="getClusterKey(cluster)"
          class="chapter-bar-row"
        >
          <div class="chapter-bar-meta">
            <span class="chapter-bar-title">
              {{ cluster.topicTitle || `Pages ${cluster.startPage}–${cluster.endPage}` }}
            </span>
            <span
              class="chapter-bar-score"
              :class="cluster.passed ? 'score--pass' : 'score--fail'"
            >
              {{ cluster.correctCount }}/{{ cluster.totalQuestions }} ({{ cluster.scorePercent }}%)
            </span>
          </div>
          <div class="chapter-bar-track">
            <div
              class="chapter-bar-fill"
              :class="cluster.passed ? 'fill--pass' : 'fill--fail'"
              :style="{ width: `${Math.max(0, Math.min(100, cluster.scorePercent))}%` }"
            />
          </div>
        </div>
      </div>

      <div class="cluster-filters">
        <button
          type="button"
          class="filter-chip"
          :class="{ 'filter-chip--active': activeFilter === 'all' }"
          @click="activeFilter = 'all'"
        >
          All ({{ clusters.length }})
        </button>
        <button
          type="button"
          class="filter-chip"
          :class="{ 'filter-chip--active': activeFilter === 'weak' }"
          @click="activeFilter = 'weak'"
        >
          Needs Attention ({{ weakClusters.length }})
        </button>
        <button
          type="button"
          class="filter-chip"
          :class="{ 'filter-chip--active': activeFilter === 'strong' }"
          @click="activeFilter = 'strong'"
        >
          Mastered ({{ masteredClusters.length }})
        </button>
      </div>
    </div>

    <!-- AI Root-Cause Diagnosis (only when there are failed questions) -->
    <div v-if="allFailedQuestions.length > 0" class="diagnosis-card">
      <div class="diagnosis-header">
        <div class="diagnosis-title-wrap">
          <BaseIcon name="sparkles" size="15" />
          <h3 class="section-heading">AI Root-Cause Diagnosis</h3>
        </div>

        <label v-if="diagnosticResult || loadingDiagnostic" class="book-context-toggle">
          <input
            type="checkbox"
            :checked="includeBookText"
            :disabled="loadingDiagnostic"
            @change="toggleBookContext"
          />
          <span>Include Book Context</span>
        </label>
      </div>

      <!-- On-demand trigger when not auto-diagnosed (e.g. passed with misses, or custom quiz) -->
      <div
        v-if="!diagnosticResult && !loadingDiagnostic && !diagnosticError"
        class="diagnosis-cta-row"
      >
        <p class="diagnosis-hint">
          Analyze {{ allFailedQuestions.length }} missed
          {{ allFailedQuestions.length === 1 ? 'question' : 'questions' }} to pinpoint the core misconception.
        </p>
        <button
          type="button"
          class="remediation-btn remediation-btn--accent"
          @click="fetchDiagnostic(includeBookText)"
        >
          Diagnose Missed Questions
        </button>
      </div>

      <p v-else-if="loadingDiagnostic" class="diagnosis-status">
        Analyzing missed questions…
      </p>

      <div v-else-if="diagnosticError" class="diagnosis-error">
        <span>{{ diagnosticError }}</span>
        <button
          type="button"
          class="remediation-btn"
          @click="fetchDiagnostic(includeBookText)"
        >
          Retry
        </button>
      </div>

      <div v-else-if="diagnosticResult" class="diagnosis-body">
        <div v-if="diagnosticResult.core_misconception" class="diagnosis-block">
          <span class="diagnosis-label">Core Misconception</span>
          <p class="diagnosis-text">{{ diagnosticResult.core_misconception }}</p>
        </div>
        <div v-if="diagnosticResult.golden_rule" class="diagnosis-block">
          <span class="diagnosis-label">Key Takeaway Rule</span>
          <p class="diagnosis-text">{{ diagnosticResult.golden_rule }}</p>
        </div>
        <div v-if="diagnosticResult.actionable_tip" class="diagnosis-block">
          <span class="diagnosis-label">Study Advice</span>
          <p class="diagnosis-text">{{ diagnosticResult.actionable_tip }}</p>
        </div>
      </div>
    </div>

    <!-- Per-cluster quick remediation actions -->
    <div v-if="visibleActionClusters.length > 0" class="actions-list">
      <div
        v-for="cluster in visibleActionClusters"
        :key="getClusterKey(cluster)"
        class="action-card"
      >
        <div v-if="clusters.length > 1" class="action-card__meta">
          <span class="action-card__title">
            {{ cluster.topicTitle || `Pages ${cluster.startPage}–${cluster.endPage}` }}
          </span>
          <span class="action-card__pages">
            Pages {{ cluster.startPage }}–{{ cluster.endPage }} ·
            {{ cluster.failedQuestions.length }} missed
          </span>
        </div>

        <div class="action-card__buttons">
          <button
            type="button"
            class="remediation-btn"
            @click="copySocraticPrompt(cluster)"
          >
            <BaseIcon :name="copiedClusterId === getClusterKey(cluster) ? 'check' : 'copy'" size="14" />
            <span>
              {{ copiedClusterId === getClusterKey(cluster) ? 'Copied Prompt' : 'Copy Socratic Prompt' }}
            </span>
          </button>

          <button
            type="button"
            class="remediation-btn"
            @click="openInTutor(cluster)"
          >
            <BaseIcon name="message-square" size="14" />
            <span>Launch Socratic Tutor</span>
          </button>

          <button
            type="button"
            class="remediation-btn"
            @click="openInReader(cluster)"
          >
            <BaseIcon name="book-open" size="14" />
            <span>Open Reader (p. {{ cluster.startPage }})</span>
          </button>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import BaseIcon from '../../components/BaseIcon.vue'
import { analyzeQuizFailure } from '../../services/appApi'

const props = defineProps({
  notebookId: {
    type: String,
    default: '',
  },
  clusters: {
    type: Array,
    required: true,
  },
  autoDiagnose: {
    type: Boolean,
    default: false,
  },
})

const router = useRouter()

const activeFilter = ref('all')
const copiedClusterId = ref('')
const includeBookText = ref(false)
const loadingDiagnostic = ref(false)
const diagnosticResult = ref(null)
const diagnosticError = ref('')

const emit = defineEmits(['filter-change'])

const allFailedQuestions = computed(() => {
  const list = []
  for (const c of props.clusters) {
    if (Array.isArray(c.failedQuestions)) {
      list.push(...c.failedQuestions)
    }
  }
  return list
})

const weakClusters = computed(() =>
  props.clusters.filter((c) => !c.passed || c.failedQuestions?.length > 0)
)

const masteredClusters = computed(() => props.clusters.filter((c) => c.passed))

const visibleActionClusters = computed(() => {
  const withMisses = props.clusters.filter(
    (c) => Array.isArray(c.failedQuestions) && c.failedQuestions.length > 0
  )
  if (props.clusters.length <= 1) return withMisses
  if (activeFilter.value === 'strong') return []
  return withMisses
})

onMounted(() => {
  if (props.autoDiagnose && allFailedQuestions.value.length > 0) {
    fetchDiagnostic(false)
  }
})

function getClusterKey(cluster) {
  return `${cluster.topicId}-${cluster.startPage}-${cluster.endPage}`
}

async function fetchDiagnostic(withBookText) {
  if (allFailedQuestions.value.length === 0) return
  loadingDiagnostic.value = true
  diagnosticError.value = ''
  diagnosticResult.value = null

  const targetClusters = props.clusters.filter(
    (c) => Array.isArray(c.failedQuestions) && c.failedQuestions.length > 0
  )
  if (targetClusters.length === 0) {
    loadingDiagnostic.value = false
    return
  }

  try {
    const requests = targetClusters.map((cluster) =>
      analyzeQuizFailure(
        props.notebookId,
        '',
        cluster.startPage,
        cluster.endPage,
        JSON.stringify(cluster.failedQuestions),
        withBookText
      )
    )
    const responses = await Promise.all(requests)

    const misconceptions = []
    const goldenRules = []
    const tips = []

    for (const res of responses) {
      if (res?.result) {
        if (res.result.core_misconception) misconceptions.push(res.result.core_misconception)
        if (res.result.golden_rule) goldenRules.push(res.result.golden_rule)
        if (res.result.actionable_tip) tips.push(res.result.actionable_tip)
      }
    }

    if (misconceptions.length > 0 || goldenRules.length > 0 || tips.length > 0) {
      diagnosticResult.value = {
        core_misconception: misconceptions.join(' '),
        golden_rule: goldenRules.join(' '),
        actionable_tip: tips.join(' '),
      }
    } else {
      const firstErr = responses.find((r) => r?.error)?.error
      diagnosticError.value = firstErr || 'Failed to generate diagnostic'
    }
  } catch (err) {
    diagnosticError.value = err?.message || 'Failed to generate diagnostic'
  } finally {
    loadingDiagnostic.value = false
  }
}

function toggleBookContext() {
  includeBookText.value = !includeBookText.value
  fetchDiagnostic(includeBookText.value)
}

function buildSocraticPromptText(cluster) {
  const chapterContext = cluster.topicTitle
    ? `Chapter "${cluster.topicTitle}" (pages ${cluster.startPage}–${cluster.endPage})`
    : `pages ${cluster.startPage}–${cluster.endPage}`

  const questionsList = (cluster.failedQuestions || [])
    .map(
      (fq, idx) =>
        `${idx + 1}. Concept: "${fq.prompt}"\n   My Answer: "${fq.userAnswer || 'Unknown'}"\n   Expected: "${fq.correctAnswer}"`
    )
    .join('\n\n')

  return `You are an expert Socratic tutor. I am studying ${chapterContext}.\n\nDuring my recent assessment, I missed the following concept questions:\n\n${questionsList}\n\nDo not simply recite the answers. Guide me with focused, thought-provoking Socratic questions to help me identify where my understanding broke down and reconstruct the underlying principles.`
}

async function copySocraticPrompt(cluster) {
  const promptText = buildSocraticPromptText(cluster)
  try {
    if (navigator?.clipboard?.writeText) {
      await navigator.clipboard.writeText(promptText)
    } else {
      const el = document.createElement('textarea')
      el.value = promptText
      document.body.appendChild(el)
      el.select()
      document.execCommand('copy')
      document.body.removeChild(el)
    }
    const key = getClusterKey(cluster)
    copiedClusterId.value = key
    setTimeout(() => {
      if (copiedClusterId.value === key) {
        copiedClusterId.value = ''
      }
    }, 2500)
  } catch (err) {
    console.warn('Failed to copy prompt to clipboard:', err)
  }
}

function openInReader(cluster) {
  router.push({
    path: '/reader',
    query: {
      notebook_id: props.notebookId || undefined,
      topic_id: cluster.topicId || undefined,
      page: cluster.startPage || undefined,
    },
  })
}

function openInTutor(cluster) {
  const promptText = buildSocraticPromptText(cluster)
  router.push({
    path: '/tutor',
    query: {
      notebookId: props.notebookId || undefined,
      topicId: cluster.topicId || undefined,
      prompt: promptText,
    },
  })
}

// Keep emit available for parent sync when needed
void emit
</script>

<style scoped>
.remediation-panel {
  display: grid;
  gap: 16px;
  width: 100%;
  margin-top: 20px;
  text-align: left;
}

.section-heading {
  margin: 0;
  font-size: 14px;
  font-weight: 700;
  color: var(--on-surface);
}

.chapter-overview {
  display: grid;
  gap: 12px;
  padding: 16px;
  border: 1px solid var(--outline-variant);
  border-radius: 12px;
  background: var(--surface-container-low);
}

.chapter-overview__header {
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.chapter-overview__count {
  font-size: 12px;
  font-weight: 600;
  color: var(--muted-text);
}

.chapter-bars {
  display: grid;
  gap: 10px;
}

.chapter-bar-row {
  display: grid;
  gap: 4px;
}

.chapter-bar-meta {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  font-size: 12.5px;
}

.chapter-bar-title {
  color: var(--on-surface);
  font-weight: 500;
}

.chapter-bar-score {
  font-weight: 600;
  white-space: nowrap;
}

.score--pass {
  color: #2ecc71;
}

.score--fail {
  color: #e74c3c;
}

.chapter-bar-track {
  height: 6px;
  border-radius: 999px;
  background: var(--surface-container-high);
  overflow: hidden;
}

.chapter-bar-fill {
  height: 100%;
  border-radius: 999px;
  transition: width 0.25s ease;
}

.fill--pass {
  background: #2ecc71;
}

.fill--fail {
  background: #e74c3c;
}

.cluster-filters {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.filter-chip {
  padding: 5px 12px;
  font-size: 12px;
  font-weight: 600;
  border-radius: 999px;
  border: 1px solid var(--outline-variant);
  background: transparent;
  color: var(--muted-text);
  cursor: pointer;
}

.filter-chip--active {
  background: var(--primary);
  border-color: var(--primary);
  color: var(--on-primary);
}

.diagnosis-card {
  display: grid;
  gap: 12px;
  padding: 16px;
  border: 1px solid var(--outline-variant);
  border-radius: 12px;
  background: var(--surface-container-low);
}

.diagnosis-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}

.diagnosis-title-wrap {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--primary);
}

.book-context-toggle {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--muted-text);
  cursor: pointer;
}

.diagnosis-cta-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}

.diagnosis-hint,
.diagnosis-status {
  margin: 0;
  font-size: 13px;
  color: var(--muted-text);
}

.diagnosis-error {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  font-size: 13px;
  color: #e74c3c;
}

.diagnosis-body {
  display: grid;
  gap: 12px;
}

.diagnosis-block {
  display: grid;
  gap: 4px;
}

.diagnosis-label {
  font-size: 11.5px;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--muted-text);
}

.diagnosis-text {
  margin: 0;
  font-size: 13.5px;
  line-height: 1.5;
  color: var(--on-surface);
}

.actions-list {
  display: grid;
  gap: 10px;
}

.action-card {
  display: grid;
  gap: 10px;
  padding: 12px 14px;
  border: 1px solid var(--outline-variant);
  border-radius: 10px;
  background: var(--surface-container-low);
}

.action-card__meta {
  display: flex;
  justify-content: space-between;
  gap: 8px;
  font-size: 12.5px;
}

.action-card__title {
  font-weight: 600;
  color: var(--on-surface);
}

.action-card__pages {
  color: var(--muted-text);
}

.action-card__buttons {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.remediation-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 7px 12px;
  font-family: inherit;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--on-surface);
  background: var(--surface-container-high);
  border: 1px solid var(--outline-variant);
  border-radius: 8px;
  cursor: pointer;
  transition: background 0.14s ease, border-color 0.14s ease;
}

.remediation-btn:hover {
  border-color: var(--primary);
}

.remediation-btn--accent {
  background: color-mix(in srgb, var(--primary) 12%, var(--surface-container-high));
  border-color: var(--primary);
  color: var(--primary);
}
</style>
