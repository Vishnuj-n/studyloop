<template>
  <StudyPageLayout
    eyebrow="Assessment"
    title="Written Assessment"
    :subtitle="activeTaskId ? 'Examiner Only recall check — explain in your own words.' : ''"
  >
    <!-- Toolbar: notebook selector -->
    <template #toolbar>
      <div class="toolbar-field">
        <span class="field-label">Question Mode</span>
        <div class="mode-toggle" role="group" aria-label="Question mode">
          <button
            type="button"
            class="mode-toggle__btn"
            :class="{ 'is-active': questionMode === 'ai' }"
            :disabled="loading || scoring"
            @click="setQuestionMode('ai')"
          >AI Custom</button>
          <button
            type="button"
            class="mode-toggle__btn"
            :class="{ 'is-active': questionMode === 'instant' }"
            :disabled="loading || scoring"
            @click="setQuestionMode('instant')"
          >Simple</button>
        </div>
      </div>
      <div class="toolbar-field">
        <label class="field-label" for="wa-notebook-select">Notebook</label>
        <select
          id="wa-notebook-select"
          v-model="selectedNotebookID"
          class="ghost-select"
          :disabled="loading || scoring || Boolean(activeTaskId)"
        >
          <option value="">— Select Notebook —</option>
          <option v-for="nb in notebooks" :key="nb.id" :value="nb.id">{{ nb.title }}</option>
        </select>
      </div>
    </template>

    <!-- ── COMPREHENSIVE TAB ───────────────────── -->
    <section class="tab-content">
      <!-- Config panel: idle / pre-question state -->
      <div v-if="!question" class="config-panel">
        <p class="config-panel__hint">
          Select a page range and generate a long-form question drawn from your notebook.
          <span v-if="selectedNotebook" class="range-hint">
            (Available: Pages {{ selectedNotebook.start_page || 1 }} – {{ selectedNotebook.end_page || selectedNotebook.page_count || 1 }})
          </span>
        </p>
        <div class="config-panel__row">
          <div class="number-field">
            <label class="field-label" for="wa-start">Start Page</label>
            <input
              id="wa-start"
              v-model.number="startPage"
              class="ghost-input"
              type="number"
              :min="selectedNotebook?.start_page || 1"
              :max="selectedNotebook?.end_page || selectedNotebook?.page_count || 99999"
              :disabled="loading || Boolean(activeTaskId)"
            />
          </div>
          <div class="number-field">
            <label class="field-label" for="wa-end">End Page</label>
            <input
              id="wa-end"
              v-model.number="endPage"
              class="ghost-input"
              type="number"
              :min="selectedNotebook?.start_page || 1"
              :max="selectedNotebook?.end_page || selectedNotebook?.page_count || 99999"
              :disabled="loading || Boolean(activeTaskId)"
            />
          </div>
          <button
            id="wa-generate-btn"
            class="primary-btn"
            :disabled="!canGenerate"
            @click="generate(false)"
          >
            {{ loading ? 'Generating…' : 'Generate Question' }}
          </button>
        </div>

        <p v-if="loading && !question" class="config-panel__status" role="status" aria-live="polite">
          Generating your question…
        </p>

        <!-- Error state -->
        <article v-if="error" class="state-panel state-panel--error">
          <p class="state-text">{{ error }}</p>
          <button
            v-if="canGenerate"
            class="primary-btn retry-generation-btn"
            :disabled="loading"
            @click="generate(true)"
          >
            Retry Generation
          </button>
        </article>
      </div>

      <!-- Active exam: question + answer -->
      <div v-if="question && !result" class="exam-area">
        <!-- Question card -->
        <article class="question-card" :class="{ 'is-loading': loading }">
          <p class="question-prompt">{{ loading ? 'Loading question…' : question.prompt }}</p>
          <div class="question-card__meta">
            <span v-if="question.sourcePageStart > 0 && question.sourcePageEnd > 0" class="source-badge">
              Pages {{ question.sourcePageStart }}–{{ question.sourcePageEnd }}
            </span>
            <span v-else class="source-badge">Source: Notebook</span>
            <button
              v-if="question.llmTier === 'instant'"
              type="button"
              class="ghost-btn"
              :disabled="scoring"
              @click="switchInstantPrompt"
            >
              Switch prompt
            </button>
          </div>
        </article>

        <!-- Answer textarea -->
        <div class="answer-field">
          <label class="field-label" for="wa-answer">Your Answer</label>
          <textarea
            id="wa-answer"
            v-model="userAnswer"
            class="ghost-textarea"
            rows="7"
            placeholder="Write or dictate your answer here…"
            spellcheck="true"
            autocomplete="off"
            :disabled="scoring"
          />
          <p class="field-reassurance">2–4 plain sentences is plenty — focus on the core idea in your own words.</p>
        </div>

        <!-- STT Tip -->
        <div class="stt-tip">
          <span class="stt-tip__icon"><BaseIcon name="sparkles" size="16" /></span>
          <span class="stt-tip__text">
            Prefer speaking? Use OS dictation (<kbd class="kbd-badge">{{ sttShortcut }}</kbd>) or offline tools like
            <a
              href="https://github.com/cjpais/Handy"
              target="_blank"
              rel="noopener noreferrer"
              class="stt-tip__link"
            >
              Handy
            </a>
            to dictate your explanation directly into the answer field.
          </span>
        </div>

        <!-- Actions row -->
        <div class="form-footer">
          <button
            id="wa-discard-btn"
            class="ghost-btn ghost-btn--danger"
            :disabled="scoring"
            @click="confirmAndReset"
          >
            Discard
          </button>
          <button
            id="wa-submit-btn"
            class="primary-btn"
            :disabled="!canSubmit"
            @click="submitAnswer"
          >
            {{ scoring ? 'Scoring…' : 'Submit Answer' }}
          </button>
        </div>

        <!-- Inline error during submission -->
        <article v-if="error" class="state-panel state-panel--error">
          <p class="state-text">{{ error }}</p>
          <button
            class="primary-btn retry-generation-btn"
            :disabled="!canSubmit"
            @click="submitAnswer"
          >
            Retry Scoring
          </button>
        </article>
      </div>

      <!-- Result panel -->
      <article v-if="result" class="result-panel" aria-live="polite">
        <div class="result-panel__score-row">
          <div class="score-display" :class="scoreClass">
            <span class="score-num">{{ formattedScore }}</span>
            <span class="score-denom">/10</span>
          </div>
          <span v-if="result.initialScore !== undefined && result.followUpUsed" class="source-badge">
            Initial: {{ result.initialScore }}/10 &rarr; Follow-up: {{ result.score }}/10
          </span>
        </div>

        <!-- 1-turn non-spoiling follow-up probe when initial score < 8/10 -->
        <div v-if="showFollowUpProbe" class="follow-up-probe">
          <p v-if="result.score >= 7" class="probe-status-note">
            Your initial answer already meets the passing threshold — answering this quick follow-up lets you strengthen it before finalizing.
          </p>
          <p v-else class="probe-status-note">
            Quick follow-up probe — fill in the missing piece before retrying.
          </p>
          <div v-if="question?.prompt || result.prompt" class="probe-context">
            <span class="field-label">Original Question</span>
            <p class="probe-context__prompt">{{ question?.prompt || result.prompt }}</p>
            <details v-if="userAnswer.trim()" class="attempt-details">
              <summary class="attempt-details__summary">View your Attempt 1 answer</summary>
              <p class="attempt-details__text">{{ userAnswer }}</p>
            </details>
          </div>
          <p v-if="result.probeHint" class="probe-hint"><strong>Focus:</strong> {{ result.probeHint }}</p>
          <p class="question-prompt">{{ result.probeQuestion }}</p>
          <div class="answer-field">
            <label class="field-label" for="wa-followup">Your Follow-up / Clarification</label>
            <textarea
              id="wa-followup"
              v-model="followUpAnswer"
              class="ghost-textarea"
              rows="4"
              placeholder="Speak or type just the missing piece (or clarify your point)…"
              spellcheck="true"
              autocomplete="off"
              :disabled="scoring"
            />
            <p class="field-reassurance">
              2–4 plain sentences is plenty. Dictate with <kbd class="kbd-badge">{{ sttShortcut }}</kbd>.
            </p>
          </div>
          <div class="form-footer">
            <button
              id="wa-reveal-feedback-btn"
              class="ghost-btn"
              :disabled="scoring"
              @click="revealFullFeedback"
            >
              Show full feedback
            </button>
            <button
              id="wa-submit-followup-btn"
              class="primary-btn"
              :disabled="!canSubmitFollowUp"
              @click="submitFollowUp"
            >
              {{ scoring ? 'Re-scoring…' : 'Submit Follow-up' }}
            </button>
          </div>
        </div>

        <div v-else class="result-panel__feedback-wrap">
          <!-- eslint-disable-next-line vue/no-v-html -->
          <div class="result-panel__feedback" v-html="renderedFeedbackMain"></div>
          <details
            v-if="renderedExpectedAnswer"
            class="expected-answer-details"
            :open="(result.score ?? 0) < 8"
          >
            <summary>Compare with model answer</summary>
            <!-- eslint-disable-next-line vue/no-v-html -->
            <div class="result-panel__feedback" v-html="renderedExpectedAnswer"></div>
          </details>
        </div>

        <p v-if="!showFollowUpProbe && remediationStatusMessage" class="remediation-status-msg">
          {{ remediationStatusMessage }}
        </p>

        <article v-if="error" class="state-panel state-panel--error">
          <p class="state-text">{{ error }}</p>
        </article>

        <div v-if="!showFollowUpProbe" class="form-footer">
          <button
            id="wa-dashboard-btn"
            class="primary-btn"
            :disabled="navigatingAway"
            @click="goToDashboard"
          >
            {{ dashboardButtonLabel }}
          </button>
          <button id="wa-new-btn" class="ghost-btn" :disabled="navigatingAway" @click="reset">
            New Question
          </button>
        </div>
      </article>
    </section>
  </StudyPageLayout>
</template>

<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import BaseIcon from '../components/BaseIcon.vue'
import {
  getNotebooks,
  generateComprehensiveExam,
  createInstantExamQuestion,
  scoreShortAnswer,
  scoreShortAnswerFollowUp,
  completeExaminerTask,
  generateFlashcards,
} from '../services/appApi.js'
import { renderMarkdown } from '../services/markdown'
import StudyPageLayout from '../components/StudyPageLayout.vue'

const route = useRoute()
const router = useRouter()

const notebooks = ref([])
const selectedNotebookID = ref('')
const startPage = ref(1)
const endPage = ref(10)
const loading = ref(false)
const scoring = ref(false)
const navigatingAway = ref(false)
const error = ref('')
const question = ref(null)
const userAnswer = ref('')
const followUpAnswer = ref('')
const feedbackRevealed = ref(false)
const taskCompleted = ref(false)
const flashcardError = ref(false)
const instantPromptIndex = ref(0)
const questionMode = ref(
  typeof localStorage !== 'undefined' && localStorage.getItem('examiner_prompt_mode') === 'instant'
    ? 'instant'
    : 'ai'
)
const result = ref(null)
let generateRequestToken = 0

const activeTaskId = computed(() =>
  String(route.query.taskId || route.query.quizTaskId || '').trim()
)

const sessionStorageKey = computed(() =>
  activeTaskId.value ? `examiner_session_${activeTaskId.value}` : ''
)

function persistSessionState() {
  if (!sessionStorageKey.value || typeof sessionStorage === 'undefined') return
  try {
    if (!question.value && !result.value) {
      sessionStorage.removeItem(sessionStorageKey.value)
      return
    }
    const payload = {
      question: question.value,
      userAnswer: userAnswer.value,
      followUpAnswer: followUpAnswer.value,
      feedbackRevealed: feedbackRevealed.value,
      initialScore: result.value?.initialScore ?? null,
      result: result.value,
      probeHint: result.value?.probeHint || '',
      probeQuestion: result.value?.probeQuestion || '',
      showFollowUpProbe: showFollowUpProbe.value,
      taskCompleted: taskCompleted.value,
    }
    sessionStorage.setItem(sessionStorageKey.value, JSON.stringify(payload))
  } catch {
    // Ignore storage quota/availability errors
  }
}

let persistTimer = null

function schedulePersistSessionState() {
  if (persistTimer) {
    clearTimeout(persistTimer)
  }
  persistTimer = setTimeout(() => {
    persistTimer = null
    persistSessionState()
  }, 250)
}

function flushPersistSessionState() {
  if (persistTimer) {
    clearTimeout(persistTimer)
    persistTimer = null
    persistSessionState()
  }
}

function clearSessionState() {
  if (persistTimer) {
    clearTimeout(persistTimer)
    persistTimer = null
  }
  if (!sessionStorageKey.value || typeof sessionStorage === 'undefined') return
  try {
    sessionStorage.removeItem(sessionStorageKey.value)
  } catch {
    // Ignore storage availability errors
  }
}

function restoreSessionState() {
  if (!sessionStorageKey.value || typeof sessionStorage === 'undefined') return false
  try {
    const raw = sessionStorage.getItem(sessionStorageKey.value)
    if (!raw) return false
    const saved = JSON.parse(raw)
    if (!saved || (!saved.question && !saved.result)) return false
    question.value = saved.question || null
    userAnswer.value = saved.userAnswer || ''
    followUpAnswer.value = saved.followUpAnswer || ''
    feedbackRevealed.value = Boolean(saved.feedbackRevealed)
    taskCompleted.value = Boolean(saved.taskCompleted)
    result.value = saved.result || null
    if (result.value && saved.initialScore !== null && saved.initialScore !== undefined) {
      result.value.initialScore = saved.initialScore
    }
    return true
  } catch {
    return false
  }
}

watch(
  [question, userAnswer, followUpAnswer, feedbackRevealed, result, taskCompleted],
  () => {
    schedulePersistSessionState()
  },
  { deep: true }
)

onBeforeUnmount(() => {
  flushPersistSessionState()
})

const INSTANT_PROMPTS = [
  "Assume you're teaching me this section from scratch—explain how it works in your own words.",
  'Explain the core mechanism or argument of this section as if teaching a peer.',
  'What problem does this section solve, and how does the solution work step by step?',
  'Summarize the most important concepts here and how they connect to each other.',
  'What would break or fail if the main idea in this section were missing or wrong?',
]

const selectedNotebook = computed(() =>
  notebooks.value.find((n) => n.id === selectedNotebookID.value)
)

let isInitialLoad = true

watch(selectedNotebookID, (newID) => {
  if (!newID || isInitialLoad) return
  const nb = notebooks.value.find((n) => n.id === newID)
  if (nb) {
    const minP = nb.start_page || 1
    const maxP = nb.end_page || nb.page_count || minP
    startPage.value = minP
    endPage.value = Math.min(minP + 5, maxP)
  }
})

const canGenerate = computed(
  () =>
    selectedNotebookID.value &&
    startPage.value > 0 &&
    endPage.value >= startPage.value &&
    !loading.value
)

const canUseInstantPrompt = computed(
  () =>
    Boolean(selectedNotebookID.value) &&
    startPage.value > 0 &&
    endPage.value >= startPage.value
)

const remediationStatusMessage = computed(() => {
  const action = result.value?.remediationAction
  if (action === 'reread') {
    return 'A focused reread task has been queued for this section.'
  }
  if (action === 'socratic_rescue') {
    return 'A Socratic Rescue tutoring session has been queued next.'
  }
  if (action === 'external_help_required') {
    return 'Flagged for external review — your next topic is unlocked on the Dashboard.'
  }
  return ''
})

const dashboardButtonLabel = computed(() => {
  if (navigatingAway.value) {
    return result.value?.flashcardsPending ? 'Generating Flashcards…' : 'Navigating…'
  }
  if (flashcardError.value) {
    return 'Retry Flashcards & Continue'
  }
  if (result.value?.flashcardsPending) {
    return 'Generate Flashcards & Continue'
  }
  if (activeTaskId.value) {
    return 'Finish & Back to Dashboard'
  }
  return 'Back to Dashboard'
})

const canSubmit = computed(() => userAnswer.value.trim().length > 0 && !scoring.value)

const showFollowUpProbe = computed(() => false)

const canSubmitFollowUp = computed(() => followUpAnswer.value.trim().length > 0 && !scoring.value)

const formattedScore = computed(() => {
  const s = result.value?.score
  if (typeof s !== 'number' || isNaN(s)) return '0'
  return Number.isInteger(s) ? String(s) : s.toFixed(1)
})

const scoreClass = computed(() => {
  const s = result.value?.score ?? 0
  if (s >= 8) return 'score--great'
  if (s >= 5) return 'score--ok'
  return 'score--low'
})

const feedbackParts = computed(() => {
  const raw = result.value?.feedback || ''
  const match = raw.match(/###\s*Expected Answer\s*\n([\s\S]*)$/i)
  if (!match) return { main: raw, expected: '' }
  return {
    main: raw.slice(0, match.index).trim(),
    expected: match[1].trim(),
  }
})

const renderedFeedbackMain = computed(() => {
  return feedbackParts.value.main ? renderMarkdown(feedbackParts.value.main) : ''
})

const renderedExpectedAnswer = computed(() => {
  return feedbackParts.value.expected ? renderMarkdown(feedbackParts.value.expected) : ''
})

const sttShortcut = computed(() => {
  if (typeof navigator === 'undefined') return 'Win + H'
  const platform = (navigator.userAgentData?.platform || navigator.platform || '').toLowerCase()
  if (platform.includes('mac')) return 'Fn Fn / Cmd + Option + O'
  return 'Win + H'
})

onMounted(async () => {
  try {
    const res = await getNotebooks()
    if (!Array.isArray(res)) {
      error.value = 'Failed to load notebooks.'
      return
    }
    notebooks.value = res.filter((n) => !n.error)

    // Read optional query parameters from router (e.g. from Quiz completion or Dashboard)
    const {
      notebookID,
      notebookId,
      startPage: queryStart,
      endPage: queryEnd,
      autoGenerate,
    } = route.query

    const targetNotebookID = String(notebookID || notebookId || '')
    if (targetNotebookID) {
      selectedNotebookID.value = targetNotebookID
    }

    const nb = notebooks.value.find((n) => n.id === selectedNotebookID.value)
    const minP = nb?.start_page || 1
    const maxP = nb?.end_page || nb?.page_count || minP

    if (queryStart && Number(queryStart) > 0) {
      startPage.value = Number(queryStart)
    } else if (nb) {
      startPage.value = minP
    }

    if (queryEnd && Number(queryEnd) >= startPage.value) {
      endPage.value = Number(queryEnd)
    } else if (nb) {
      endPage.value = Math.min(startPage.value + 5, maxP)
    }

    const restored = restoreSessionState()

    const isAutoGenerate = Array.isArray(autoGenerate)
      ? autoGenerate.includes('true')
      : autoGenerate === 'true'

    if (isAutoGenerate && selectedNotebookID.value) {
      await router.replace({ query: { ...route.query, autoGenerate: undefined } })
      if (!restored) {
        if (questionMode.value === 'instant') {
          await useInstantPrompt()
        } else {
          await generate(false)
        }
      }
    }
  } catch {
    error.value = 'Failed to load notebooks.'
  } finally {
    isInitialLoad = false
  }
})

async function goToDashboard() {
  if (navigatingAway.value) return
  navigatingAway.value = true
  error.value = ''
  flashcardError.value = false

  const taskIdForCards = activeTaskId.value
  const isFlashcardsPending =
    route.query.flashcardsPending === 'true' || Boolean(result.value?.flashcardsPending)
  const query = {}

  if (taskIdForCards && isFlashcardsPending) {
    try {
      const genResult = await generateFlashcards(taskIdForCards)
      if (genResult?.error) {
        error.value = genResult.error
        flashcardError.value = true
        navigatingAway.value = false
        return
      }
      if (genResult?.rewards) {
        window.dispatchEvent(
          new CustomEvent('study-reward-earned', { detail: { rewards: genResult.rewards } })
        )
      }
      const cardsCount = genResult?.cards_scheduled || 0
      if (cardsCount > 0) {
        query.flashcardsCreated = cardsCount
      }
      if (result.value) {
        result.value.flashcardsPending = false
      }
      await router.replace({
        query: {
          ...route.query,
          taskId: undefined,
          quizTaskId: undefined,
          flashcardsPending: undefined,
        },
      })
    } catch (err) {
      console.warn('[FLASHCARD_PIPELINE] Deferred flashcard generation failed in WrittenAssessment:', err)
      error.value = err?.message || 'Flashcard generation failed. Please retry.'
      flashcardError.value = true
      navigatingAway.value = false
      return
    }
  }

  clearSessionState()
  router.push({ path: '/dashboard', query })
}

async function generate(isRetry = false) {
  const reqToken = ++generateRequestToken
  error.value = ''
  flashcardError.value = false
  result.value = null
  if (!isRetry) userAnswer.value = ''
  loading.value = true
  try {
    const res = await generateComprehensiveExam(
      selectedNotebookID.value,
      startPage.value,
      endPage.value,
      activeTaskId.value
    )
    if (reqToken !== generateRequestToken) return
    if (res.error) {
      question.value = null
      error.value = res.error
      return
    }
    question.value = {
      questionId: res.questionID,
      prompt: res.prompt,
      topicId: res.topicID,
      notebookId: res.notebook_id,
      startPage: res.start_page,
      endPage: res.end_page,
      llmTier: res.llm_tier,
      sourcePageStart: res.source_page_start,
      sourcePageEnd: res.source_page_end,
    }
  } catch (e) {
    if (reqToken !== generateRequestToken) return
    question.value = null
    error.value = e?.message ?? 'Exam generation failed.'
  } finally {
    if (reqToken === generateRequestToken) {
      loading.value = false
    }
  }
}

const scrollToTop = () => document.querySelector('.content-shell')?.scrollTo({ top: 0, behavior: 'smooth' })

async function setQuestionMode(mode) {
  if (questionMode.value === mode) return
  questionMode.value = mode
  await onQuestionModeChange()
}

async function onQuestionModeChange() {
  if (typeof localStorage !== 'undefined') {
    localStorage.setItem('examiner_prompt_mode', questionMode.value)
  }
  if (result.value || userAnswer.value.trim() || !selectedNotebookID.value) return
  if (questionMode.value === 'instant') {
    await useInstantPrompt()
  } else {
    await generate(false)
  }
}

async function useInstantPrompt() {
  if (!canUseInstantPrompt.value) return
  const reqToken = ++generateRequestToken
  error.value = ''
  flashcardError.value = false
  result.value = null
  userAnswer.value = ''
  followUpAnswer.value = ''
  feedbackRevealed.value = false
  taskCompleted.value = false
  loading.value = true
  try {
    const prompt = INSTANT_PROMPTS[instantPromptIndex.value % INSTANT_PROMPTS.length]
    const res = await createInstantExamQuestion(
      selectedNotebookID.value,
      startPage.value,
      endPage.value,
      prompt
    )
    if (reqToken !== generateRequestToken) return
    if (res.error) {
      question.value = null
      error.value = res.error
      return
    }
    question.value = {
      questionId: res.questionID,
      prompt: res.prompt,
      topicId: res.topicID,
      notebookId: res.notebook_id,
      startPage: res.start_page,
      endPage: res.end_page,
      llmTier: res.llm_tier,
      sourcePageStart: res.source_page_start,
      sourcePageEnd: res.source_page_end,
    }
  } catch (e) {
    if (reqToken !== generateRequestToken) return
    error.value = e?.message ?? 'Failed to start instant prompt.'
  } finally {
    if (reqToken === generateRequestToken) {
      loading.value = false
    }
  }
}

async function switchInstantPrompt() {
  if (userAnswer.value.trim().length > 0 && !window.confirm('Switch prompt and discard your current draft?')) {
    return
  }
  instantPromptIndex.value = (instantPromptIndex.value + 1) % INSTANT_PROMPTS.length
  await useInstantPrompt()
}

async function maybeFinalizeQuizTask() {
  const currentTaskId = activeTaskId.value
  if (!currentTaskId || taskCompleted.value) return
  const qId = question.value?.questionId || ''
  if (!qId) {
    error.value = 'Invalid question: missing question ID for task completion.'
    return
  }
  try {
    const res = await completeExaminerTask(currentTaskId, qId)
    if (res?.error) {
      error.value = res.error
      return
    }
    taskCompleted.value = true
    if (res?.rewards) {
      window.dispatchEvent(
        new CustomEvent('study-reward-earned', { detail: { rewards: res.rewards } })
      )
    }
    if (result.value) {
      result.value.flashcardsPending = Boolean(res.flashcards_pending)
      result.value.remediationAction = res.remediation_action || ''
      result.value.followUpTaskId = res.follow_up_task_id || ''
      result.value.passed = Boolean(res.passed)
      result.value.passingScore = res.passing_score
    }
  } catch (e) {
    error.value = e?.message ?? 'Failed to complete queued examiner task.'
  }
}

async function revealFullFeedback() {
  feedbackRevealed.value = true
  if (result.value) {
    await maybeFinalizeQuizTask()
  }
}

async function submitFollowUp() {
  if (!question.value || !result.value || !followUpAnswer.value.trim()) return
  error.value = ''
  scoring.value = true
  try {
    const res = await scoreShortAnswerFollowUp(
      question.value.questionId,
      userAnswer.value.trim(),
      followUpAnswer.value.trim(),
      result.value.probeQuestion || ''
    )
    if (res.error) {
      error.value = res.error
      return
    }
    const initialScore = result.value.score
    result.value = {
      questionId: res.question_id,
      prompt: res.prompt,
      score: res.score,
      initialScore,
      followUpUsed: true,
      feedback: res.feedback,
      probeHint: '',
      probeQuestion: '',
      flashcardsPending: false,
      remediationAction: '',
      followUpTaskId: '',
    }
    feedbackRevealed.value = true
    await maybeFinalizeQuizTask()
    scrollToTop()
  } catch (e) {
    error.value = e?.message ?? 'Follow-up scoring failed.'
  } finally {
    scoring.value = false
  }
}

async function submitAnswer() {
  if (!question.value || !userAnswer.value.trim()) return
  if (!question.value.questionId) {
    error.value = 'Invalid question: missing question ID'
    return
  }
  error.value = ''
  scoring.value = true
  try {
    const res = await scoreShortAnswer(question.value.questionId, userAnswer.value.trim())
    if (res.error) {
      error.value = res.error
      return
    }
    const hasProbe = res.score < 8 && Boolean(res.probe_question)
    feedbackRevealed.value = !hasProbe
    result.value = {
      questionId: res.question_id,
      prompt: res.prompt,
      score: res.score,
      initialScore: res.score,
      followUpUsed: false,
      feedback: res.feedback,
      probeHint: res.probe_hint || '',
      probeQuestion: res.probe_question || '',
      flashcardsPending: false,
      remediationAction: '',
      followUpTaskId: '',
    }
    if (!hasProbe) {
      await maybeFinalizeQuizTask()
    }
    scrollToTop()
  } catch (e) {
    error.value = e?.message ?? 'Scoring failed.'
  } finally {
    scoring.value = false
  }
}

function confirmAndReset() {
  if (userAnswer.value.trim().length > 0 && !window.confirm('Discard your typed answer?')) {
    return
  }
  reset()
}

function reset() {
  generateRequestToken++
  loading.value = false
  question.value = null
  result.value = null
  userAnswer.value = ''
  followUpAnswer.value = ''
  feedbackRevealed.value = false
  taskCompleted.value = false
  flashcardError.value = false
  error.value = ''
  clearSessionState()
  scrollToTop()
}
</script>

<style scoped>
/* ── Toolbar ──────────────────────────────────── */
.toolbar-field {
  display: grid;
  gap: 4px;
}

.field-label {
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.1em;
  text-transform: uppercase;
  color: var(--muted-text);
}

.ghost-select {
  appearance: none;
  width: 100%;
  padding: 8px 32px 8px 12px;
  background: var(--surface-container-lowest)
    url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='10' height='6' fill='none'%3E%3Cpath d='M1 1l4 4 4-4' stroke='%2364707d' stroke-width='1.5' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E")
    no-repeat right 12px center;
  border: 1px solid var(--outline-variant);
  border-radius: 10px;
  font: inherit;
  font-size: 14px;
  color: var(--on-surface);
  cursor: pointer;
  transition: border-color 0.15s ease;
  max-width: 280px;
}

.ghost-select:focus {
  outline: none;
  border-color: var(--primary);
}

.ghost-select:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

/* ── Tab content ──────────────────────────────── */
.tab-content {
  display: grid;
  gap: 20px;
  animation: fadeIn 0.18s ease;
}

.mode-toggle {
  display: inline-flex;
  padding: 3px;
  border-radius: 10px;
  background: var(--surface-container-low);
  border: 1px solid var(--outline-variant);
  gap: 2px;
}

.mode-toggle__btn {
  border: none;
  border-radius: 7px;
  padding: 6px 12px;
  font: inherit;
  font-size: 13px;
  font-weight: 600;
  color: var(--muted-text);
  background: transparent;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease, transform 0.1s ease;
}

.mode-toggle__btn:active:not(:disabled) {
  transform: scale(0.96);
}

.mode-toggle__btn.is-active {
  background: var(--surface-container-high, var(--surface-container));
  color: var(--on-surface);
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.25);
}

.mode-toggle__btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

@keyframes fadeIn {
  from {
    opacity: 0;
    transform: translateY(4px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}

/* ── Config panel ─────────────────────────────── */
.config-panel {
  background: var(--surface-container-low);
  border-radius: 16px;
  padding: 24px;
  display: grid;
  gap: 16px;
}

.config-panel__hint {
  margin: 0;
  font-size: 14px;
  color: var(--muted-text);
  line-height: 1.5;
}

.range-hint {
  display: inline-block;
  margin-left: 0.5rem;
  color: var(--color-accent, #6366f1);
  font-weight: 500;
}

.config-panel__row {
  display: flex;
  gap: 12px;
  align-items: flex-end;
  flex-wrap: wrap;
}

.number-field {
  display: grid;
  gap: 4px;
}

/* Ghost input: suggestion of a border, no hard box */
.ghost-input {
  width: 96px;
  padding: 8px 12px;
  background: var(--surface-container-lowest);
  border: 1px solid var(--outline-variant);
  border-radius: 10px;
  font: inherit;
  font-size: 14px;
  color: var(--on-surface);
  transition: border-color 0.15s ease;
}

.ghost-input:focus {
  outline: none;
  border-color: var(--primary);
}

.ghost-input:disabled {
  opacity: 0.5;
}

/* ── State panels ─────────────────────────────── */
.state-panel {
  background: var(--surface-container-low);
  border-radius: 16px;
  padding: 40px 24px;
  text-align: center;
}

.state-panel--error .state-text {
  color: #b42318;
}

.state-text {
  margin: 0;
  font-size: 15px;
  color: var(--muted-text);
}

.retry-generation-btn {
  margin-top: 12px;
  min-width: 120px;
}

/* ── Exam area ────────────────────────────────── */
.exam-area {
  display: grid;
  gap: 16px;
}

/* Question card: tonal elevation + left accent */
.question-card.is-loading .question-prompt {
  color: var(--muted-text);
}

.question-card {
  background: var(--surface-container);
  border: 1px solid var(--outline-variant);
  border-radius: 14px;
  padding: 24px 28px;
  display: grid;
  gap: 14px;
}

.question-prompt {
  margin: 0;
  font-family: 'Manrope', sans-serif;
  font-size: 20px;
  font-weight: 650;
  letter-spacing: -0.015em;
  color: var(--on-surface);
  line-height: 1.45;
}

.source-badge {
  display: inline-flex;
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.1em;
  text-transform: uppercase;
  color: var(--muted-text);
  background: var(--surface-container-low);
  border-radius: 999px;
  padding: 4px 12px;
  width: fit-content;
}

/* STT Tip banner */
.stt-tip {
  display: flex;
  align-items: center;
  gap: 8px;
  background: transparent;
  padding: 2px 2px 0;
  font-size: 12.5px;
  color: var(--muted-text);
}

.stt-tip__icon {
  font-size: 16px;
  flex-shrink: 0;
}

.stt-tip__text {
  line-height: 1.5;
}

.stt-tip__link {
  color: var(--primary);
  text-decoration: underline;
  font-weight: 600;
}

.kbd-badge {
  display: inline-block;
  padding: 1px 6px;
  font-size: 11px;
  font-family: inherit;
  font-weight: 700;
  color: var(--on-surface);
  background: var(--surface-container-highest, rgba(255, 255, 255, 0.1));
  border: 1px solid var(--outline-variant);
  border-radius: 6px;
}

/* Answer field */
.answer-field {
  display: grid;
  gap: 6px;
}

.ghost-textarea {
  width: 100%;
  padding: 18px 20px;
  background: var(--surface-container-low);
  border: 1px solid var(--outline-variant);
  border-radius: 14px;
  font: inherit;
  font-size: 15.5px;
  color: var(--on-surface);
  resize: vertical;
  line-height: 1.65;
  box-sizing: border-box;
  transition: border-color 0.15s ease, box-shadow 0.15s ease;
  min-height: 180px;
}

.ghost-textarea:focus {
  outline: none;
  border-color: var(--primary);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--primary) 18%, transparent);
}

.ghost-textarea:disabled {
  opacity: 0.5;
}

/* ── Form footer ──────────────────────────────── */
.form-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding-top: 8px;
  border-top: 1px solid var(--outline-variant);
  flex-wrap: wrap;
}

/* ── Ghost secondary button ───────────────────── */
.ghost-btn {
  padding: 11px 20px;
  border: 1px solid var(--outline-variant);
  border-radius: 12px;
  background: transparent;
  font: inherit;
  font-size: 14px;
  font-weight: 600;
  color: var(--muted-text);
  cursor: pointer;
  transition:
    border-color 0.15s ease,
    color 0.15s ease;
}

.ghost-btn:hover:not(:disabled) {
  border-color: var(--primary);
  color: var(--on-surface);
}

.ghost-btn--danger:hover:not(:disabled) {
  border-color: #ef4444;
  color: #dc2626;
}

.ghost-btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

/* ── Primary CTA ──────────────────────────────── */
.primary-btn {
  border: 0;
  border-radius: 12px;
  padding: 11px 24px;
  color: var(--on-primary);
  font-family: inherit;
  font-size: 14px;
  font-weight: 700;
  background: linear-gradient(15deg, var(--primary-dim), var(--primary));
  cursor: pointer;
  transition:
    transform 0.14s ease,
    filter 0.14s ease;
  white-space: nowrap;
}

.primary-btn:hover:not(:disabled) {
  filter: brightness(1.08);
}

.primary-btn:active:not(:disabled) {
  transform: scale(0.96);
}

.primary-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

/* ── Result panel ─────────────────────────────── */
.result-panel {
  background: var(--surface-container-lowest);
  border-radius: 16px;
  padding: 32px 24px;
  display: grid;
  gap: 20px;
}

.result-panel__score-row {
  display: flex;
  align-items: center;
  gap: 16px;
  flex-wrap: wrap;
}

.score-display {
  display: flex;
  align-items: baseline;
  gap: 4px;
}

.score-num {
  font-family: 'Manrope', sans-serif;
  font-size: 48px;
  font-weight: 700;
  letter-spacing: -0.03em;
  line-height: 1;
}

.score-denom {
  font-size: 18px;
  color: var(--muted-text);
  font-weight: 500;
}

/* Score tonal colors */
.score--great .score-num {
  color: #16a34a;
}
.score--ok .score-num {
  color: #ea580c;
}
.score--low .score-num {
  color: #dc2626;
}

.result-panel__feedback-wrap {
  display: grid;
  gap: 12px;
}

.expected-answer-details {
  border: 1px solid var(--outline-variant);
  border-radius: 12px;
  padding: 10px 14px;
  background: var(--surface-container-low);
}

.expected-answer-details summary {
  cursor: pointer;
  font-size: 13px;
  font-weight: 600;
  color: var(--muted-text);
  list-style: none;
}

.expected-answer-details summary::-webkit-details-marker {
  display: none;
}

.expected-answer-details summary::before {
  content: '▸ ';
}

.expected-answer-details[open] summary::before {
  content: '▾ ';
}

.expected-answer-details[open] summary {
  margin-bottom: 8px;
  color: var(--on-surface);
}

.result-panel__feedback {
  margin: 0;
  font-size: 15px;
  color: var(--on-surface);
  line-height: 1.65;
  max-width: 72ch;
}

.result-panel__feedback :deep(p) {
  margin: 0 0 12px 0;
}

.result-panel__feedback :deep(p:last-child) {
  margin-bottom: 0;
}

.result-panel__feedback :deep(h1),
.result-panel__feedback :deep(h2),
.result-panel__feedback :deep(h3),
.result-panel__feedback :deep(h4) {
  margin: 16px 0 8px 0;
  color: var(--on-surface);
  font-weight: 700;
}

.result-panel__feedback :deep(ul),
.result-panel__feedback :deep(ol) {
  margin: 8px 0 12px 0;
  padding-left: 20px;
}

.result-panel__feedback :deep(li) {
  margin: 4px 0;
}

.result-panel__feedback :deep(code) {
  background: var(--surface-container-high);
  padding: 2px 6px;
  border-radius: 4px;
  font-family: monospace;
  font-size: 0.9em;
}

.result-panel__feedback :deep(blockquote) {
  border-left: 3px solid var(--primary);
  margin: 12px 0;
  padding-left: 12px;
  color: var(--muted-text);
}

.question-card__meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.follow-up-probe {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 16px;
  border-radius: 12px;
  background: var(--surface-container-low);
}

.config-panel__status {
  margin: 0;
  font-size: 13px;
  color: var(--muted-text);
  font-style: italic;
}

.field-reassurance {
  margin: 0;
  font-size: 12px;
  color: var(--muted-text);
}

.probe-status-note {
  margin: 0;
  font-size: 13px;
  font-weight: 600;
  color: var(--on-surface);
}

.probe-context {
  display: grid;
  gap: 6px;
  padding: 12px;
  border-radius: 10px;
  background: var(--surface-container-lowest);
  border: 1px solid var(--outline-variant);
}

.probe-context__prompt {
  margin: 0;
  font-size: 14px;
  color: var(--on-surface);
  line-height: 1.5;
}

.attempt-details {
  margin-top: 4px;
}

.attempt-details__summary {
  cursor: pointer;
  font-size: 12px;
  font-weight: 600;
  color: var(--muted-text);
}

.attempt-details__text {
  margin: 6px 0 0;
  font-size: 13px;
  color: var(--muted-text);
  line-height: 1.5;
  white-space: pre-wrap;
}

.remediation-status-msg {
  margin: 0;
  padding: 10px 14px;
  border-radius: 10px;
  background: var(--surface-container-low);
  font-size: 13px;
  font-weight: 600;
  color: var(--on-surface);
}

.probe-hint {
  margin: 0;
  font-size: 13px;
  color: var(--muted-text);
}

/* ── Responsive ───────────────────────────────── */
@media (max-width: 720px) {
  .config-panel__row {
    flex-direction: column;
    align-items: flex-start;
  }

  .ghost-textarea {
    font-size: 14px;
  }

  .score-num {
    font-size: 40px;
  }
}

@media (prefers-reduced-motion: reduce) {
  .tab-content {
    animation: none;
  }
}
</style>
