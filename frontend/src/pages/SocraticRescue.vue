<template>
  <section class="rescue-page">
    <header class="page-header">
      <p class="eyebrow">Remediation</p>
      <h1>Concept Rescue</h1>
      <p class="subtitle">Quiz needs another look. Complete the Concept Rescue session below to unlock your retry.</p>
    </header>

    <div v-if="loading" class="loading-state">
      <div class="spinner"></div>
      <p>Retrieving source content...</p>
    </div>

    <div v-else-if="error" class="error-state">
      <p class="error-msg">{{ error }}</p>
      <button type="button" class="action-btn" @click="goBack">Back to Dashboard</button>
    </div>

    <div v-else class="split-layout">
      <!-- Option A: In-App Adaptive Tutor -->
      <section class="lane left-lane card in-app-lane">
        <header class="lane-header">
          <h2>Option A: Chat In-App</h2>
          <span class="lane-badge badge-primary">Interactive Tutor</span>
        </header>

        <div class="lane-content">
          <p class="option-desc">
            Resolve this concept rescue directly within our interactive learning environment. The
            in-app Adaptive Tutor will explain your quiz mistakes, clarify concepts with examples, and guide you to master the material.
          </p>

          <div class="features-list">
            <div class="feature-item">
              <span class="feature-icon">
                <BaseIcon name="chat" size="18" />
              </span>
              <div>
                <strong>Interactive Dialogue</strong>
                <p class="feature-sub">
                  Engage in a live, guided conversation grounded in your material.
                </p>
              </div>
            </div>
            <div class="feature-item">
              <span class="feature-icon">
                <BaseIcon name="book" size="18" />
              </span>
              <div>
                <strong>Context Grounded</strong>
                <p class="feature-sub">
                  The tutor retrieves relevant sections dynamically from this notebook.
                </p>
              </div>
            </div>
          </div>

          <div class="action-box">
            <button type="button" class="tutor-btn" @click="startInAppTutor">
              Start Adaptive Tutor Chat <BaseIcon name="arrow-right" size="13" />
            </button>
          </div>
        </div>
      </section>

      <!-- Option B: External AI Prompt -->
      <section class="lane right-lane card external-lane">
        <header class="lane-header">
          <h2>Option B: Use External AI</h2>
          <span class="lane-badge badge-secondary">External Prompt</span>
        </header>

        <div class="lane-content">
          <p class="option-desc">
            Prefer using an external AI like ChatGPT, Claude, or Gemini? Copy our pre-engineered Adaptive Tutor prompt containing your quiz mistakes and notebook source material.
          </p>

          <div class="summary-package-box">
            <ul class="package-items">
              <li class="package-item">
                <span class="item-icon">
                  <BaseIcon name="help-circle" size="18" />
                </span>
                <div class="item-details">
                  <strong>{{ failedQuestions?.length || 0 }} Failed Quiz Questions</strong>
                  <span class="item-sub">Incorrect attempts and target concepts included</span>
                </div>
              </li>
              <li class="package-item">
                <span class="item-icon">
                  <BaseIcon name="book" size="18" />
                </span>
                <div class="item-details">
                  <strong>Source Material Excerpt</strong>
                  <span class="item-sub">{{ notebookTitle ? `From "${notebookTitle}"` : 'Target notebook text & context' }}</span>
                </div>
              </li>
              <li class="package-item">
                <span class="item-icon">
                  <BaseIcon name="brain" size="18" />
                </span>
                <div class="item-details">
                  <strong>Adaptive Concept Tutor</strong>
                  <span class="item-sub">Analyzes mistakes, explains concepts with examples & checks understanding</span>
                </div>
              </li>
            </ul>

            <details class="prompt-details">
              <summary class="preview-toggle-btn">
                <BaseIcon name="eye" size="14" />
                <span>Preview Raw Prompt</span>
              </summary>
              <textarea class="raw-prompt-preview" readonly :value="fullPrompt"></textarea>
            </details>
          </div>

          <div class="action-box external-actions">
            <button
              type="button"
              class="copy-btn-primary"
              :class="{ copied: copied }"
              @click="copyPromptToClipboard"
            >
              <span v-if="copied" class="copy-icon">
                <BaseIcon name="check" size="16" />
              </span>
              <span v-else class="copy-icon">
                <BaseIcon name="copy" size="16" />
              </span>
              {{ copied ? 'Prompt Copied to Clipboard!' : 'Copy Rescue Prompt' }}
            </button>

            <div class="completion-row">
              <p class="completion-instruction">
                Done with external chat?
              </p>
              <button
                type="button"
                class="complete-btn"
                :disabled="completing"
                @click="finishRescueSession"
              >
                <span v-if="completing">Completing...</span>
                <span v-else>Mark Done & Retry <BaseIcon name="arrow-right" size="13" /></span>
              </button>
            </div>
          </div>
        </div>
      </section>
    </div>
  </section>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import BaseIcon from '../components/BaseIcon.vue'
import {
  getTopicSectionsContent,
  completeRescue,
  getTaskContext,
  activateTask,
} from '../services/appApi'

const route = useRoute()
const router = useRouter()

const loading = ref(true)
const error = ref('')
const completing = ref(false)
const copied = ref(false)

const topicID = ref('')
const notebookID = ref('')
const taskID = ref('')
const startPage = ref(1)
const endPage = ref(10)
const sourceText = ref('')
const notebookTitle = ref('')
const failedQuestions = ref([])
const failedQuestionsError = ref(null)

const fullPrompt = ref('')

onMounted(async () => {
  taskID.value = route.query.taskId || route.query.task_id || ''

  if (!taskID.value) {
    error.value = 'Missing required route context (taskId).'
    loading.value = false
    return
  }

  try {
    loading.value = true
    const contextRes = await getTaskContext(taskID.value)
    if (contextRes?.error) {
      error.value = `Failed to load task context: ${contextRes.error}`
      loading.value = false
      return
    }
    fullPrompt.value = contextRes.external_prompt || ''
    const task = contextRes?.task
    if (!task) {
      error.value = 'Task not found.'
      loading.value = false
      return
    }
    topicID.value = task.topic_id || ''
    notebookID.value = task.notebook_id || ''
    // ponytail: resume straight into in-app tutor if already chosen for this task
    if (localStorage.getItem(`rescue_mode_${taskID.value}`) === 'in_app') {
      router.replace({ path: '/tutor', query: { notebook_id: notebookID.value, topic_id: topicID.value, taskId: taskID.value } })
      return
    }
    startPage.value = Number.parseInt(task.start_page, 10) || 1
    endPage.value = Number.parseInt(task.end_page, 10) || 10

    if (task.payload_json) {
      try {
        const payload = JSON.parse(task.payload_json)
        if (payload && payload.failed_questions) {
          failedQuestions.value = payload.failed_questions
        }
      } catch (e) {
        console.error('Failed to parse task payload_json:', e)
        failedQuestionsError.value = 'Failed to load failed questions due to a malformed payload.'
      }
    }

    // Activate the task on mount to transition from PENDING to ACTIVE
    const activate = await activateTask(taskID.value)
    if (activate?.error && activate.error !== 'ErrTaskNotPending') {
      error.value = `Failed to activate task: ${activate.error}`
      loading.value = false
      return
    }
  } catch (err) {
    error.value = `Failed to fetch task context: ${err.message || err}`
    loading.value = false
    return
  } finally {
    loading.value = false
  }

  if (!topicID.value) {
    error.value = 'Task does not specify a topic.'
    return
  }

  await loadSourceContent()
})

async function loadSourceContent() {
  loading.value = true
  error.value = ''
  try {
    const res = await getTopicSectionsContent(topicID.value, notebookID.value)
    if (res.error) {
      error.value = res.error
      return
    }

    notebookTitle.value = res.notebook_title || ''
    sourceText.value = res.content || ''
  } catch (err) {
    error.value = 'Failed to fetch topic source: ' + (err.message || err)
  } finally {
    loading.value = false
  }
}

async function copyPromptToClipboard() {
  try {
    await navigator.clipboard.writeText(fullPrompt.value)
    copied.value = true
    setTimeout(() => {
      copied.value = false
    }, 3000)
  } catch (err) {
    console.error('Failed to copy to clipboard', err)
  }
}

function startInAppTutor() {
  localStorage.setItem(`rescue_mode_${taskID.value}`, 'in_app')
  router.push({
    path: '/tutor',
    query: {
      notebook_id: notebookID.value,
      topic_id: topicID.value,
      taskId: taskID.value,
    },
  })
}

async function finishRescueSession() {
  if (completing.value) return
  completing.value = true
  error.value = ''
  try {
    const res = await completeRescue(taskID.value)
    if (res && res.error) {
      error.value = res.error
      completing.value = false
      return
    }
    if (res?.rewards) {
      window.dispatchEvent(
        new CustomEvent('study-reward-earned', { detail: { rewards: res.rewards } })
      )
    }
    localStorage.removeItem(`rescue_mode_${taskID.value}`)
    localStorage.removeItem(`rescue_chat_${taskID.value}`)
    // Successfully completed! Route directly to the quiz if task id is returned, else fallback to dashboard
    const nextRoute = res?.quiz_task_id ? `/quiz?taskId=${res.quiz_task_id}` : '/dashboard'
    router.push(nextRoute)
  } catch (err) {
    error.value = 'Failed to complete session: ' + (err.message || err)
    completing.value = false
  }
}

function goBack() {
  router.push('/dashboard')
}
</script>

<style scoped>
.rescue-page {
  display: flex;
  flex-direction: column;
  gap: 24px;
  min-height: 100%;
  padding: 16px 8px;
  font-family: 'Inter', sans-serif;
  color: var(--on-surface);
}

.page-header {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.eyebrow {
  margin: 0;
  font-size: 12px;
  font-weight: 700;
  letter-spacing: 0.15em;
  text-transform: uppercase;
  color: #d35400;
}

h1 {
  margin: 0;
  font-size: 40px;
  font-family: 'Manrope', sans-serif;
  font-weight: 800;
  letter-spacing: -0.03em;
  color: var(--on-surface);
  line-height: 1.1;
}

.subtitle {
  margin: 0;
  font-size: 14px;
  color: var(--muted-text);
}

.loading-state,
.error-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 16px;
  flex: 1;
  padding: 48px;
  background: var(--surface-container-low);
  border-radius: 16px;
  border: 1px solid var(--outline-variant);
}

.spinner {
  width: 40px;
  height: 40px;
  border: 3.5px solid var(--outline-variant);
  border-top-color: #d35400;
  border-radius: 50%;
  animation: spin 0.8s linear infinite;
}

.error-msg {
  color: #eb5e55;
  font-weight: 600;
  font-size: 15px;
  text-align: center;
}

.split-layout {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 24px;
  flex: 1;
  align-items: stretch;
}

.lane {
  display: flex;
  flex-direction: column;
  min-width: 0;
  height: 100%;
}

.card {
  background: var(--surface-container-lowest);
  border: 1px solid var(--outline-variant);
  border-radius: 20px;
  padding: 24px;
  box-shadow: 0 4px 20px rgba(0, 0, 0, 0.02);
  transition: border-color 0.25s ease;
}

.card:hover {
  border-color: rgba(211, 84, 0, 0.25);
}

.lane-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  border-bottom: 1px solid var(--outline-variant);
  padding-bottom: 16px;
  margin-bottom: 20px;
}

.lane-header h2 {
  margin: 0;
  font-size: 20px;
  font-family: 'Manrope', sans-serif;
  font-weight: 700;
  color: var(--on-surface);
}

.lane-badge {
  font-size: 11px;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  padding: 4px 10px;
  border-radius: 8px;
}

.badge-primary {
  background: rgba(0, 91, 193, 0.1);
  color: #005bc1;
}

.badge-secondary {
  background: rgba(211, 84, 0, 0.1);
  color: #d35400;
}

.lane-content {
  display: flex;
  flex-direction: column;
  gap: 20px;
  flex: 1;
}

.option-desc {
  margin: 0;
  font-size: 14px;
  line-height: 1.6;
  color: var(--muted-text);
  min-height: 44px;
}

.features-list {
  display: flex;
  flex-direction: column;
  gap: 16px;
  background: var(--surface-container-low);
  border-radius: 14px;
  padding: 20px;
  border: 1px solid var(--outline-variant);
  flex: 1;
}

.feature-item {
  display: flex;
  gap: 14px;
  align-items: flex-start;
  text-align: left;
}

.feature-icon {
  font-size: 20px;
  line-height: 1;
}

.feature-item strong {
  display: block;
  font-size: 14px;
  font-weight: 700;
  color: var(--on-surface);
  margin-bottom: 2px;
}

.feature-sub {
  margin: 0;
  font-size: 12.5px;
  color: var(--muted-text);
  line-height: 1.4;
}

.summary-package-box {
  display: flex;
  flex-direction: column;
  gap: 14px;
  background: var(--surface-container-low);
  border-radius: 14px;
  padding: 16px 20px;
  border: 1px solid var(--outline-variant);
  flex: 1;
}

.preview-toggle-btn {
  background: transparent;
  border: 1px solid var(--outline-variant);
  color: var(--on-surface);
  border-radius: 6px;
  padding: 4px 10px;
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  transition: all 0.2s ease;
}

.preview-toggle-btn:hover {
  background: var(--surface-container-lowest);
  border-color: #d35400;
  color: #d35400;
}

.package-items {
  list-style: none;
  padding: 0;
  margin: 0;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.package-item {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  text-align: left;
}

.item-icon {
  font-size: 18px;
  line-height: 1.2;
}

.item-details strong {
  display: block;
  font-size: 13.5px;
  font-weight: 700;
  color: var(--on-surface);
}

.item-sub {
  display: block;
  font-size: 12px;
  color: var(--muted-text);
  line-height: 1.3;
}

.action-box {
  margin-top: auto;
  border-top: 1px solid var(--outline-variant);
  padding-top: 16px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.tutor-btn {
  width: 100%;
  background: linear-gradient(135deg, #005bc1, #0077ff);
  color: white;
  border: none;
  border-radius: 10px;
  padding: 13px;
  font-weight: 700;
  font-size: 14px;
  cursor: pointer;
  transition:
    opacity 0.2s,
    transform 0.15s;
  box-shadow: 0 4px 12px rgba(0, 91, 193, 0.2);
}

.tutor-btn:hover {
  opacity: 0.95;
  transform: translateY(-1px);
}

.copy-btn-primary {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  background: linear-gradient(135deg, #d35400, #e67e22);
  color: white;
  border: none;
  border-radius: 10px;
  padding: 13px;
  font-size: 14px;
  font-weight: 700;
  cursor: pointer;
  transition: all 0.2s ease;
  box-shadow: 0 4px 12px rgba(211, 84, 0, 0.2);
}

.copy-btn-primary:hover {
  opacity: 0.95;
  transform: translateY(-1px);
}

.copy-btn-primary.copied {
  background: #27ae60;
  box-shadow: 0 4px 12px rgba(39, 174, 96, 0.2);
}

.completion-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  padding-top: 6px;
}

.completion-instruction {
  margin: 0;
  font-size: 12.5px;
  color: var(--muted-text);
}

.complete-btn {
  background: var(--surface-container-low);
  border: 1px solid var(--outline-variant);
  color: var(--on-surface);
  border-radius: 8px;
  padding: 8px 14px;
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.2s ease;
  white-space: nowrap;
}

.complete-btn:hover:not(:disabled) {
  background: var(--outline-variant);
  border-color: var(--outline);
}

.complete-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

/* Inline Collapsible Preview */
.prompt-details {
  border-top: 1px dashed var(--outline-variant);
  padding-top: 10px;
}

.prompt-details summary {
  list-style: none;
}

.prompt-details summary::-webkit-details-marker {
  display: none;
}

.raw-prompt-preview {
  margin-top: 10px;
  width: 100%;
  box-sizing: border-box;
  height: 120px;
  background: var(--surface-container-lowest);
  border: 1px solid var(--outline-variant);
  border-radius: 8px;
  padding: 10px;
  resize: none;
  font-family: 'SFMono-Regular', Consolas, 'Liberation Mono', Menlo, monospace;
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--on-surface);
  outline: none;
}

.action-btn {
  background: var(--primary);
  color: var(--on-primary);
  border: none;
  border-radius: 8px;
  padding: 10px 20px;
  font-weight: 600;
  cursor: pointer;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 900px) {
  .split-layout {
    grid-template-columns: 1fr;
    gap: 16px;
  }
}
</style>
