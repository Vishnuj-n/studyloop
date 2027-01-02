<template>
  <div class="flashcards-page-root">
    <!-- Deck Manager Modal -->
    <FlashcardDeckManagerModal
      :show="showDeckManager"
      @close="showDeckManager = false"
      @updated="onDeckUpdated"
    />

    <StudyPageLayout
      eyebrow="Retention"
      title="Flashcards"
      :subtitle="queueMode ? `Queue session · ${sessionRemaining} remaining` : ''"
    >
      <!-- Toolbar: notebook selector & deck manager -->
      <template #toolbar>
        <div class="toolbar-actions-row">
          <div class="toolbar-field">
            <label class="field-label" for="fc-notebook-select">Notebook</label>
            <select
              id="fc-notebook-select"
              v-model="selectedNotebookID"
              class="ghost-select"
              :disabled="loading || reviewing"
            >
              <option value="">— Select Notebook —</option>
              <option v-for="nb in notebooks" :key="nb.id" :value="nb.id">{{ nb.title }}</option>
            </select>
          </div>

          <button
            id="fc-deck-manager-btn"
            type="button"
            class="deck-manager-btn"
            title="Manage all flashcards, pause notebooks, and view FSRS metrics"
            @click="showDeckManager = true"
          >
            <BaseIcon name="layers" size="15" />
            <span>Manage Decks</span>
          </button>
        </div>
      </template>

      <!-- ── COMPREHENSIVE TAB ───────────────────── -->
      <section class="tab-content">
      <!-- Loading queue session -->
      <article v-if="loading && queueMode" class="state-panel">
        <p class="state-text">Loading review session…</p>
      </article>

      <!-- Config panel: page range (manual practice mode) -->
      <div v-else-if="!reviewing && !queueMode" class="config-panel">
        <p class="config-panel__hint">Enter the page range to extract flashcards from.</p>
        <div class="manual-notice">
          <svg
            width="15"
            height="15"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="2"
          >
            <circle cx="12" cy="12" r="10" />
            <line x1="12" y1="8" x2="12" y2="12" />
            <line x1="12" y1="16" x2="12.01" y2="16" />
          </svg>
          <span
            >Note: Manually generated flashcards are for quick practice and are not added to your
            scheduled retention review queue.</span
          >
        </div>
        <div class="config-panel__row">
          <div class="number-field">
            <label class="field-label" for="fc-start">Start Page</label>
            <input
              id="fc-start"
              v-model.number="startPage"
              class="ghost-input"
              type="number"
              min="1"
              :disabled="loading"
            />
          </div>
          <div class="number-field">
            <label class="field-label" for="fc-end">End Page</label>
            <input
              id="fc-end"
              v-model.number="endPage"
              class="ghost-input"
              type="number"
              min="1"
              :disabled="loading"
            />
          </div>
          <BaseButton
            id="fc-generate-btn"
            :disabled="!canGenerate"
            :loading="loading"
            @click="generate"
          >
            Generate Cards
          </BaseButton>
        </div>
        <ErrorMessage :message="error" />
      </div>

      <!-- Review session -->
      <div v-if="reviewing && currentCard" class="review-session">
        <ErrorMessage :message="error" />
        <!-- Progress row -->
        <div class="progress-row">
          <p class="progress-label">
            Card {{ currentCardNumber }} of {{ cards.length }}
            <span
              v-if="!queueMode"
              class="manual-badge"
              title="Manually generated session — not added to retention queue"
            >
              Practice Mode
            </span>
          </p>
          <div class="progress-track">
            <div
              class="progress-fill"
              :style="{ width: `${progressPercent}%` }"
            />
          </div>
        </div>

        <!-- Flashcard -->
        <div class="flashcard" :class="{ flipped }">
          <div class="card-inner">
            <!-- Front -->
            <div class="card-face card-front">
              <div v-if="currentCardOrigin || currentBookTitle" class="card-book-badge" :title="currentCardOrigin || currentBookTitle">
                <svg
                  width="13"
                  height="13"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                >
                  <path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20" />
                  <path d="M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2z" />
                </svg>
                <span class="book-badge-text">{{ currentCardOrigin || currentBookTitle }}</span>
              </div>
              <button
                v-if="queueMode"
                class="suspend-btn"
                title="Suspend card (Shift+S)"
                aria-label="Suspend card"
                :disabled="isSubmittingReview"
                @click.stop="suspendCard"
              >
                <svg
                  width="18"
                  height="18"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                >
                  <circle cx="12" cy="12" r="10" />
                  <line x1="4.93" y1="4.93" x2="19.07" y2="19.07" />
                </svg>
              </button>
              <!-- eslint-disable-next-line vue/no-v-html -->
              <p class="card-text" v-html="currentCard.prompt"></p>
              <button id="fc-reveal-btn" class="reveal-btn" title="Show Answer (Space)" @click="flipped = true">
                Show Answer
              </button>
            </div>
            <!-- Back -->
            <div class="card-face card-back">
              <div v-if="currentCardOrigin || currentBookTitle" class="card-book-badge" :title="currentCardOrigin || currentBookTitle">
                <svg
                  width="13"
                  height="13"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                >
                  <path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20" />
                  <path d="M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2z" />
                </svg>
                <span class="book-badge-text">{{ currentCardOrigin || currentBookTitle }}</span>
              </div>
              <button
                v-if="queueMode"
                class="suspend-btn"
                title="Suspend card (Shift+S)"
                aria-label="Suspend card"
                :disabled="isSubmittingReview"
                @click.stop="suspendCard"
              >
                <svg
                  width="18"
                  height="18"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                >
                  <circle cx="12" cy="12" r="10" />
                  <line x1="4.93" y1="4.93" x2="19.07" y2="19.07" />
                </svg>
              </button>
              <!-- eslint-disable-next-line vue/no-v-html -->
              <p class="card-text answer-text" v-html="currentCard.answer"></p>
              <div class="card-action-links">
                <button class="flip-back-btn" title="Show Question (Space)" @click="flipped = false">Show Question</button>
                <button
                  v-if="canViewCardNote"
                  type="button"
                  class="view-note-btn"
                  title="View study notes for this chapter"
                  @click.stop="goToTopicNotes"
                >
                  <BaseIcon name="book-open" size="13" />
                  <span>View Note</span>
                </button>
                <button
                  v-if="cardPageNumber"
                  type="button"
                  class="view-pdf-btn"
                  :title="`Open textbook at page ${cardPageNumber}`"
                  @click.stop="goToCardPageInReader"
                >
                  <BaseIcon name="file-text" size="13" />
                  <span>p. {{ cardPageNumber }} ↗</span>
                </button>
              </div>
              <div class="rating-row">
                <button
                  v-for="r in ratings"
                  :id="`fc-rate-${r.key}`"
                  :key="r.key"
                  :class="['rating-btn', `rating-btn--${r.key}`]"
                  :title="`${r.label} (${r.value})`"
                  :disabled="isSubmittingReview"
                  @click="rate(r.key)"
                >
                  <span v-if="getCardInterval(r.key)" class="rating-interval">{{ getCardInterval(r.key) }}</span>
                  <div class="rating-label-wrap">
                    <BaseIcon v-if="r.icon" :name="r.icon" size="13" />
                    <span>{{ r.label }}</span>
                  </div>
                </button>
              </div>
            </div>
          </div>
        </div>

        <!-- Info tooltip -->
        <div
          class="info-trigger"
          @mouseenter="showInfoTooltip = true"
          @mouseleave="showInfoTooltip = false"
          @focusin="showInfoTooltip = true"
          @focusout="showInfoTooltip = false"
          @keydown.escape="showInfoTooltip = false"
        >
          <button
            class="info-btn"
            type="button"
            aria-label="Rating and shortcut guide"
            :aria-expanded="showInfoTooltip"
            @click="showInfoTooltip = !showInfoTooltip"
          >
            <svg
              width="16"
              height="16"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="2"
            >
              <circle cx="12" cy="12" r="10" />
              <line x1="12" y1="16" x2="12" y2="12" />
              <line x1="12" y1="8" x2="12.01" y2="8" />
            </svg>
          </button>
          <Transition name="tooltip">
            <div v-if="showInfoTooltip" class="info-tooltip">
              <p class="tooltip-title">Rating & Shortcut Guide</p>
              <div class="tooltip-items">
                <div class="tooltip-item">
                  <span class="tooltip-key again"><kbd>1</kbd> Again</span>
                  <span class="tooltip-desc"
                    >You forgot it completely. You'll see this card again soon.</span
                  >
                </div>
                <div class="tooltip-item">
                  <span class="tooltip-key hard"><kbd>2</kbd> Hard</span>
                  <span class="tooltip-desc">You got it, but it was a struggle.</span>
                </div>
                <div class="tooltip-item">
                  <span class="tooltip-key good"><kbd>3</kbd> Good</span>
                  <span class="tooltip-desc">You knew it after thinking for a moment.</span>
                </div>
                <div class="tooltip-item">
                  <span class="tooltip-key easy"><kbd>4</kbd> Easy</span>
                  <span class="tooltip-desc">You knew it right away, no thinking needed.</span>
                </div>
                <div class="tooltip-divider"></div>
                <div class="tooltip-item">
                  <span class="tooltip-key suspend">Suspend</span>
                  <span class="tooltip-desc">Bad card? Hide it forever. Your data stays safe.</span>
                </div>
                <div class="tooltip-shortcuts-list">
                  <div class="tooltip-shortcut">Press <kbd>Space</kbd> to flip card</div>
                  <div class="tooltip-shortcut">Press <kbd>1</kbd>-<kbd>4</kbd> to rate answer</div>
                  <div class="tooltip-shortcut">Press <kbd>Shift</kbd> + <kbd>S</kbd> to suspend</div>
                </div>
              </div>
            </div>
          </Transition>
        </div>
      </div>

      <!-- Session complete -->
      <div v-if="reviewing && !currentCard" class="done-panel">
        <p class="eyebrow-inline">Session Complete</p>
        <p class="done-count">
          <span class="done-num">{{ cards.length }}</span>
          card{{ cards.length !== 1 ? 's' : '' }} reviewed.
        </p>
        <BaseButton id="fc-new-session-btn" @click="reset">New Session</BaseButton>
      </div>
    </section>
  </StudyPageLayout>
</div>
</template>

<script setup>
import { ref, computed, onMounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  activateTask,
  completeReviewSession,
  getNotebooks,
  getNotebookTopicTree,
  getTopicStudyNoteSlots,
  generateManualFlashcards,
  getReviewSession,
  recordCardReview,
  suspendFlashcard,
  getUserSettings,
} from '../services/appApi.js'
import BaseButton from '../components/BaseButton.vue'
import BaseIcon from '../components/BaseIcon.vue'
import ErrorMessage from '../components/ErrorMessage.vue'
import StudyPageLayout from '../components/StudyPageLayout.vue'
import FlashcardDeckManagerModal from '../components/FlashcardDeckManagerModal.vue'
import { playCardRatingTick } from '../utils/audioJuice'
import { useToast } from '../composables/useToast'
import { useShortcuts } from '../composables/useShortcuts'

const { showNotice, showError } = useToast()
const route = useRoute()
const router = useRouter()

const initialTaskId = route.query.taskId ? String(route.query.taskId) : ''
const initialNotebookId = route.query.notebookId ? String(route.query.notebookId) : ''

const showDeckManager = ref(false)
const notebooks = ref([])
const selectedNotebookID = ref(initialNotebookId)
const startPage = ref(1)
const endPage = ref(10)
const loading = ref(Boolean(initialTaskId))
const error = ref('')
const cards = ref([])
const reviewIndex = ref(0)
const reviewing = ref(false)
const flipped = ref(false)
const isSubmittingReview = ref(false)
const analyticsEnabled = ref(false)
const anonymousUserID = ref('')
const reviewTaskID = ref(initialTaskId)
const sessionRemaining = ref(0)
const queueMode = computed(() => Boolean(reviewTaskID.value))
const showInfoTooltip = ref(false)

const ratings = [
  { key: 'again', label: 'Again', icon: 'x', value: 1 },
  { key: 'hard', label: 'Hard', icon: 'refresh', value: 2 },
  { key: 'good', label: 'Good', icon: 'check', value: 3 },
  { key: 'easy', label: 'Easy', icon: 'zap', value: 4 },
]

function getCardInterval(key) {
  const card = currentCard.value
  if (!card || !card.intervals) return ''
  return card.intervals[key] || ''
}

const canGenerate = computed(
  () =>
    selectedNotebookID.value &&
    startPage.value > 0 &&
    endPage.value >= startPage.value &&
    !loading.value
)
const currentCard = computed(() => cards.value[reviewIndex.value] ?? null)
const currentCardNumber = computed(() => {
  if (queueMode.value) {
    if (cards.value.length === 0) return 0
    return Math.min(cards.value.length, Math.max(1, cards.value.length - sessionRemaining.value + 1))
  }
  return reviewIndex.value + 1
})
const progressPercent = computed(() => {
  if (cards.value.length === 0) return 0
  return (currentCardNumber.value / cards.value.length) * 100
})

const availableTopics = ref([])
const currentCardTopic = computed(() => {
  const card = currentCard.value
  if (!card) return null
  const tid = card.topic_id || card.topicId
  if (tid && availableTopics.value.length > 0) {
    const match = availableTopics.value.find((t) => t.topic_id === tid)
    if (match) return match
  }
  if (card.page && availableTopics.value.length > 0) {
    const pageNum = Number(card.page)
    const match = availableTopics.value.find(
      (t) => (!selectedNotebookID.value || t.notebook_id === selectedNotebookID.value) &&
             t.start_page <= pageNum && t.end_page >= pageNum
    )
    if (match) return match
  }
  if (selectedNotebookID.value && availableTopics.value.length > 0) {
    const firstMatch = availableTopics.value.find((t) => t.notebook_id === selectedNotebookID.value)
    if (firstMatch) return firstMatch
  }
  return null
})

const currentCardTopicID = computed(() => {
  const card = currentCard.value
  if (card?.topic_id) return card.topic_id
  if (card?.topicId) return card.topicId
  return currentCardTopic.value?.topic_id || ''
})

// Resolve the source notebook for the current card, preferring the card's own notebook_id
// (populated for inherited-profile cards) over the task's selectedNotebookID.
const currentCardNotebookID = computed(() => {
  return currentCard.value?.notebook_id || currentCardTopic.value?.notebook_id || selectedNotebookID.value || ''
})

const canViewCardNote = computed(() => {
  return Boolean(currentCardTopicID.value || selectedNotebookID.value)
})

// ponytail: extract page number if valid int > 0
const cardPageNumber = computed(() => {
  const p = Number(currentCard.value?.page)
  return Number.isFinite(p) && p > 0 ? p : null
})

function goToTopicNotes() {
  const topicId = currentCardTopicID.value
  const nbId = currentCardNotebookID.value || undefined
  const cardPage = currentCard.value?.page ? Number(currentCard.value.page) : undefined
  router.push({
    path: '/notes',
    query: {
      topicId: topicId || undefined,
      notebookId: nbId,
      page: cardPage || undefined,
      from: 'flashcards',
      taskId: route.query.taskId || undefined,
    },
  })
}

const topicSlotsCache = new Map()

async function goToCardPageInReader() {
  if (!cardPageNumber.value) return
  const topic = currentCardTopic.value
  const topicId = currentCardTopicID.value
  const nbId = currentCardNotebookID.value || undefined
  const targetPage = cardPageNumber.value

  let sessionStart = topic?.start_page || targetPage
  let sessionEnd = topic?.end_page || targetPage

  // ponytail: match against actual bounded reading sessions for the topic if available
  if (topicId) {
    try {
      let slots = topicSlotsCache.get(topicId)
      if (!slots) {
        const res = await getTopicStudyNoteSlots(topicId)
        slots = (res && Array.isArray(res.slots)) ? res.slots : []
        topicSlotsCache.set(topicId, slots)
      }
      const matched = slots.find((s) => s.start_page && s.end_page && s.start_page <= targetPage && s.end_page >= targetPage)
      if (matched) {
        sessionStart = matched.start_page
        sessionEnd = matched.end_page
      }
    } catch (err) {
      console.warn('Failed to fetch reading session slots for flashcard jump:', err)
    }
  }

  router.push({
    path: '/reader',
    query: {
      notebookId: nbId,
      topicId: topicId || undefined,
      page: targetPage,
      sessionStart,
      sessionEnd,
      from: 'flashcards',
      flashcardTaskId: route.query.taskId || undefined,
    },
  })
}

const currentBookTitle = computed(() => {
  const nb = notebooks.value.find((n) => n.id === selectedNotebookID.value)
  if (!nb?.title) return ''
  return nb.title.replace(/\.(pdf|apkg|anki|zip|epub|txt|md|docx)$/i, '').trim()
})

const currentCardOrigin = computed(() => {
  const c = currentCard.value
  if (!c) return ''
  const parts = []
  if (c.profile_name) {
    parts.push(c.profile_name)
  }
  const book = (c.notebook_title || currentBookTitle.value || '').replace(/\.(pdf|apkg|anki|zip|epub|txt|md|docx)$/i, '').trim()
  const topic = (c.topic_title || '').trim()
  if (book && topic && book.toLowerCase() !== topic.toLowerCase()) {
    parts.push(`${book} · ${topic}`)
  } else if (book) {
    parts.push(book)
  } else if (topic) {
    parts.push(topic)
  }
  return parts.join(' · ')
})

async function onDeckUpdated() {
  // Refresh active session if currently in queue mode
  if (route.query.taskId && reviewing.value) {
    await loadQueueSession(String(route.query.taskId), String(route.query.notebookId || ''))
  }
}

onMounted(async () => {
  // Kick off queue session loading immediately without waiting for metadata
  const queuePromise = route.query.taskId
    ? loadQueueSession(String(route.query.taskId), String(route.query.notebookId || ''))
    : Promise.resolve()

  const loadMetadata = async () => {
    try {
      const res = await getNotebooks()
      notebooks.value = Array.isArray(res) ? res.filter((n) => !n.error) : []
    } catch {
      error.value = 'Failed to load notebooks.'
    }
    try {
      const tree = await getNotebookTopicTree()
      const flattened = []
      if (Array.isArray(tree)) {
        for (const nb of tree) {
          const nid = nb.notebook_id || nb.id || ''
          if (Array.isArray(nb.topics)) {
            for (const t of nb.topics) {
              flattened.push({
                topic_id: t.topic_id || t.id,
                notebook_id: nid,
                title: t.title,
                start_page: Number(t.start_page) || 0,
                end_page: Number(t.end_page) || 0,
              })
            }
          }
        }
      }
      availableTopics.value = flattened
    } catch (err) {
      console.error('Failed to load topic tree in Flashcards:', err)
    }
    try {
      const settings = await getUserSettings()
      analyticsEnabled.value = settings?.analytics_enabled ?? false
      anonymousUserID.value = settings?.anonymous_user_id ?? ''
    } catch (err) {
      console.error('Failed to load user settings in Flashcards:', err)
    }
  }

  await Promise.all([queuePromise, loadMetadata()])
})

watch(
  () => route.query.taskId,
  async (newTaskId) => {
    if (newTaskId && newTaskId !== reviewTaskID.value) {
      await loadQueueSession(String(newTaskId), String(route.query.notebookId || ''))
    }
  }
)

// Shortcut cleanup is automatic via useShortcuts lifecycle hooks

async function generate() {
  error.value = ''
  cards.value = []
  reviewIndex.value = 0
  flipped.value = false
  reviewing.value = false
  loading.value = true
  try {
    const res = await generateManualFlashcards(
      selectedNotebookID.value,
      startPage.value,
      endPage.value
    )
    if (res.error) {
      error.value = res.error
      return
    }
    cards.value = res.cards ?? []
    if (cards.value.length) reviewing.value = true
  } catch (e) {
    error.value = e?.message ?? 'Flashcard generation failed.'
  } finally {
    loading.value = false
  }
}

async function handleQueueCompletion() {
  const completeRes = await completeReviewSession(reviewTaskID.value)
  if (completeRes?.error) {
    error.value = `Failed to complete session: ${completeRes.error}`
    return false
  }

  if (completeRes?.rewards) {
    window.dispatchEvent(
      new CustomEvent('study-reward-earned', { detail: { rewards: completeRes.rewards } })
    )
  }

  router.push('/dashboard')
  return true
}

async function rate(ratingKey) {
  const card = currentCard.value
  if (!card || isSubmittingReview.value) return

  const targetCardID = card.card_id || card.id
  if (!targetCardID) {
    error.value = 'Invalid card identifier.'
    return
  }

  // Validate ratingKey against available ratings
  const validRating = ratings.find((r) => r.key === ratingKey)
  if (!validRating) {
    error.value = 'Invalid rating selection. Please try again.'
    return
  }

  playCardRatingTick(ratingKey)

  isSubmittingReview.value = true
  try {
    if (queueMode.value) {
      const isAgain = ratingKey === 'again'
      const wasLastCard = !isAgain && sessionRemaining.value <= 1

      const res = await recordCardReview(reviewTaskID.value, targetCardID, validRating.value)
      if (res?.error) {
        error.value = `Failed to save review: ${res.error}`
        showError(res.error)
        return
      }

      flipped.value = false
      if (isAgain) {
        const [requeued] = cards.value.splice(reviewIndex.value, 1)
        if (requeued) cards.value.push(requeued)
        if (reviewIndex.value >= cards.value.length) {
          reviewIndex.value = 0
        }
      } else if (wasLastCard) {
        await handleQueueCompletion()
        return
      } else {
        sessionRemaining.value = Math.max(0, sessionRemaining.value - 1)
        reviewIndex.value++
      }
      return
    }
    flipped.value = false
    if (ratingKey === 'again') {
      const [requeued] = cards.value.splice(reviewIndex.value, 1)
      if (requeued) cards.value.push(requeued)
    } else {
      reviewIndex.value++
    }
  } catch (e) {
    error.value = `Failed to save review: ${e?.message ?? 'Unknown error'}`
  } finally {
    isSubmittingReview.value = false
  }
}

function reset() {
  reviewing.value = false
  cards.value = []
  reviewIndex.value = 0
  flipped.value = false
  isSubmittingReview.value = false
  error.value = ''
  reviewTaskID.value = ''
  sessionRemaining.value = 0
}

async function suspendCard() {
  const card = currentCard.value
  if (!card || !queueMode.value || isSubmittingReview.value) return

  const targetCardID = card.card_id || card.id
  if (!targetCardID) {
    error.value = 'Invalid card identifier.'
    return
  }

  isSubmittingReview.value = true
  try {
    const res = await suspendFlashcard(reviewTaskID.value, targetCardID)
    if (res?.error) {
      error.value = `Failed to suspend card: ${res.error}`
      return
    }
    showNotice('Card Suspended')
    await loadQueueSession(reviewTaskID.value)
  } catch (e) {
    error.value = `Failed to suspend card: ${e?.message ?? 'Unknown error'}`
  } finally {
    isSubmittingReview.value = false
  }
}

// ── Flashcard keyboard shortcuts ─────────────────────────────────────────────
// Registered via useShortcuts so they integrate with the global scope stack.
// The deck manager modal owns a higher scope and consumes its own keys, so
// these bindings naturally go dormant while that modal is open.
useShortcuts({
  scope: 'flashcards',
  bindings: [
    // Shift+S — suspend card (queue mode only)
    {
      key: 'S',
      shift: true,
      handler() {
        if (!queueMode.value || showDeckManager.value || !reviewing.value || !currentCard.value) return
        suspendCard()
      },
    },
    // Space — flip card
    {
      key: ' ',
      handler() {
        if (showDeckManager.value || !reviewing.value || !currentCard.value) return
        flipped.value = !flipped.value
      },
    },
    // 1..4 — rate card (only when answer revealed)
    {
      key: '1',
      handler() {
        if (showDeckManager.value || !reviewing.value || !currentCard.value || !flipped.value) return
        rate('again')
      },
    },
    {
      key: '2',
      handler() {
        if (showDeckManager.value || !reviewing.value || !currentCard.value || !flipped.value) return
        rate('hard')
      },
    },
    {
      key: '3',
      handler() {
        if (showDeckManager.value || !reviewing.value || !currentCard.value || !flipped.value) return
        rate('good')
      },
    },
    {
      key: '4',
      handler() {
        if (showDeckManager.value || !reviewing.value || !currentCard.value || !flipped.value) return
        rate('easy')
      },
    },
  ],
})

async function loadQueueSession(taskID, notebookID = '') {
  error.value = ''
  loading.value = true
  reviewTaskID.value = taskID
  if (notebookID) selectedNotebookID.value = notebookID
  try {
    const activateRes = await activateTask(taskID)
    if (activateRes?.error) {
      if (activateRes.error === 'ErrTaskCompleted') {
        showNotice('This review task is already completed.')
        router.push('/dashboard')
        return
      }
      if (activateRes.code !== 409) {
        error.value = activateRes.error
        reviewing.value = false
        cards.value = []
        reviewTaskID.value = ''
        return
      }
    }
    const res = await getReviewSession(taskID, notebookID)
    if (res.error) {
      error.value = res.error
      reviewing.value = false
      cards.value = []
      reviewTaskID.value = ''
      return
    }
    const session = res.session
    if (session?.task?.id) {
      reviewTaskID.value = session.task.id
    }
    if (session?.task?.notebook_id) {
      selectedNotebookID.value = session.task.notebook_id
    }
    cards.value = Array.isArray(session?.cards) ? session.cards : []
    reviewIndex.value = Number(session?.next_pending_idx ?? -1)
    sessionRemaining.value = Number(session?.remaining ?? 0)
    reviewing.value = cards.value.length > 0
    flipped.value = false
    if (sessionRemaining.value <= 0 || cards.value.length === 0) {
      await handleQueueCompletion()
      return
    }
    if (reviewIndex.value < 0 || reviewIndex.value >= cards.value.length) {
      reviewIndex.value = 0
    }
  } catch (e) {
    error.value = e?.message ?? 'Failed to load queue session'
    reviewing.value = false
    cards.value = []
    reviewTaskID.value = ''
  } finally {
    loading.value = false
  }
}
</script>

<style scoped>
/* Toolbar & Inputs */
.toolbar-actions-row {
  display: flex;
  align-items: flex-end;
  gap: 12px;
  flex-wrap: wrap;
}

.deck-manager-btn {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding: 8px 14px;
  height: 38px;
  background: var(--surface-container-lowest);
  border: 1px solid var(--outline-variant);
  border-radius: 10px;
  color: var(--on-surface);
  font-family: inherit;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.15s ease;
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.04);
}

.deck-manager-btn:hover {
  background: var(--surface-container);
  border-color: var(--primary);
  color: var(--primary);
}

.deck-manager-btn:active {
  transform: scale(0.96);
}

.toolbar-field,
.number-field {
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
.ghost-select,
.ghost-input {
  background: var(--surface-container-lowest);
  border: 1px solid var(--outline-variant);
  border-radius: 10px;
  font: inherit;
  font-size: 14px;
  color: var(--on-surface);
  transition: border-color 0.15s ease;
}
.ghost-select {
  appearance: none;
  width: 100%;
  max-width: 220px;
  padding: 8px 32px 8px 12px;
  cursor: pointer;
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='10' height='6' fill='none'%3E%3Cpath d='M1 1l4 4 4-4' stroke='%2364707d' stroke-width='1.5' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E");
  background-repeat: no-repeat;
  background-position: right 12px center;
}
.ghost-input {
  width: 96px;
  padding: 8px 12px;
}
.ghost-select:focus,
.ghost-input:focus {
  outline: none;
  border-color: var(--primary);
}
.ghost-select:disabled,
.ghost-input:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

/* Panels & Layout */
.tab-content {
  display: grid;
  gap: 16px;
  position: relative;
  animation: fadeIn 0.18s ease;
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

.state-panel {
  background: var(--surface-container-low);
  border-radius: 16px;
  padding: 48px 24px;
  text-align: center;
}

.state-text {
  margin: 0;
  font-size: 15px;
  color: var(--muted-text);
}

.config-panel,
.done-panel {
  background: var(--surface-container-low);
  border-radius: 16px;
  padding: 24px;
  display: grid;
  gap: 16px;
}
.done-panel {
  padding: 48px 24px;
  justify-items: center;
  text-align: center;
}
.config-panel__hint {
  margin: 0;
  font-size: 14px;
  color: var(--muted-text);
  line-height: 1.5;
}
.config-panel__row {
  display: flex;
  gap: 12px;
  align-items: flex-end;
  flex-wrap: wrap;
}

.manual-notice {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 14px;
  background: color-mix(in srgb, var(--primary) 8%, var(--surface-container-lowest));
  border: 1px solid var(--outline-variant);
  border-radius: 10px;
  font-size: 13px;
  color: var(--on-surface);
  line-height: 1.4;
}
.manual-notice svg {
  flex-shrink: 0;
  color: var(--primary);
}
.manual-badge {
  display: inline-flex;
  align-items: center;
  margin-left: 8px;
  padding: 2px 8px;
  background: color-mix(in srgb, var(--primary) 12%, transparent);
  color: var(--primary);
  border-radius: 6px;
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.04em;
  text-transform: uppercase;
}

/* Review Session & Progress */
.review-session {
  display: grid;
  gap: 16px;
  justify-items: center;
}
.progress-row {
  width: 100%;
  max-width: 720px;
  display: grid;
  gap: 6px;
}
.progress-label {
  margin: 0;
  font-size: 12px;
  color: var(--muted-text);
  font-weight: 600;
  text-align: center;
}
.progress-track {
  height: 3px;
  background: var(--surface-container-low);
  border-radius: 999px;
  overflow: hidden;
}
.progress-fill {
  height: 100%;
  background: linear-gradient(90deg, var(--primary-dim), var(--primary));
  border-radius: 999px;
  transition: width 0.3s ease;
}

.card-book-badge {
  position: absolute;
  top: 16px;
  left: 20px;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 500;
  color: var(--muted-text);
  max-width: calc(100% - 80px);
  z-index: 2;
  pointer-events: none;
  opacity: 0.85;
}
.book-badge-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Flashcard Flip */
.flashcard {
  width: 100%;
  max-width: 720px;
  perspective: 1200px;
}
.card-inner {
  position: relative;
  width: 100%;
  min-height: 420px;
  padding-bottom: 58%;
  transform-style: preserve-3d;
  transition: transform 0.5s cubic-bezier(0.4, 0, 0.2, 1);
  border-radius: 20px;
}
.flashcard.flipped .card-inner {
  transform: rotateY(180deg);
}
.card-face {
  position: absolute;
  inset: 0;
  backface-visibility: hidden;
  border-radius: 20px;
  border: 1px solid var(--outline-variant);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 20px;
  padding: 40px 36px;
}
.card-front {
  background: var(--surface-container-lowest);
}
.card-back {
  background: var(--surface-container-low);
  transform: rotateY(180deg);
}
.card-text {
  margin: 0;
  font-size: 18px;
  font-weight: 500;
  color: var(--on-surface);
  text-align: center;
  line-height: 1.65;
  max-width: 54ch;
  white-space: pre-line;
}
.card-text :deep(img),
.card-text img {
  max-width: 100%;
  max-height: 260px;
  object-fit: contain;
  border-radius: 10px;
  margin: 12px auto;
  display: block;
}
.card-text :deep(audio),
.card-text audio {
  max-width: 100%;
  width: 320px;
  height: 40px;
  margin: 12px auto;
  display: block;
}
.answer-text {
  font-weight: 600;
  color: var(--primary);
}

/* Buttons */
.reveal-btn {
  border: 0;
  border-radius: 12px;
  padding: 10px 24px;
  font: inherit;
  font-size: 14px;
  font-weight: 700;
  color: var(--on-primary);
  background: linear-gradient(15deg, var(--primary-dim), var(--primary));
  cursor: pointer;
  transition:
    transform 0.14s ease,
    filter 0.14s ease;
}
.reveal-btn:hover {
  filter: brightness(1.08);
}
.reveal-btn:active {
  transform: scale(0.96);
}

.rating-row {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
  justify-content: center;
}
.rating-btn {
  display: inline-flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 3px;
  padding: 8px 16px;
  min-width: 82px;
  border: 0;
  border-radius: 10px;
  font: inherit;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  transition:
    transform 0.1s ease,
    filter 0.12s ease;
  background: var(--surface-container-lowest);
  color: var(--on-surface);
}
.rating-interval {
  font-size: 11px;
  font-weight: 700;
  opacity: 0.75;
  letter-spacing: 0.02em;
}
.rating-label-wrap {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}
.rating-btn:active:not(:disabled) {
  transform: scale(0.95);
}
.rating-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.rating-btn--again:hover:not(:disabled) {
  background: color-mix(in srgb, #ef4444 14%, var(--surface-container-lowest));
  color: #dc2626;
}
.rating-btn--hard:hover:not(:disabled) {
  background: color-mix(in srgb, #f97316 14%, var(--surface-container-lowest));
  color: #ea580c;
}
.rating-btn--good:hover:not(:disabled) {
  background: color-mix(in srgb, #22c55e 14%, var(--surface-container-lowest));
  color: #16a34a;
}
.rating-btn--easy:hover:not(:disabled) {
  background: color-mix(in srgb, #8b5cf6 14%, var(--surface-container-lowest));
  color: #7c3aed;
}

.suspend-btn {
  position: absolute;
  top: 12px;
  right: 12px;
  width: 32px;
  height: 32px;
  border: 0;
  border-radius: 8px;
  background: color-mix(in srgb, var(--on-surface) 6%, transparent);
  color: var(--muted-text);
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: all 0.15s ease;
  z-index: 2;
}
.suspend-btn:hover:not(:disabled) {
  background: color-mix(in srgb, #ef4444 14%, transparent);
  color: #dc2626;
}
.suspend-btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.card-action-links {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  justify-content: center;
  margin: 4px 0;
}

.flip-back-btn {
  border: 0;
  border-radius: 8px;
  padding: 6px 16px;
  font: inherit;
  font-size: 13px;
  font-weight: 600;
  color: var(--primary);
  background: var(--surface-container-highest);
  cursor: pointer;
  transition:
    background-color 0.15s ease,
    transform 0.1s ease;
}
.flip-back-btn:hover {
  background: var(--surface-container-high);
}
.flip-back-btn:active {
  transform: scale(0.97);
}

.view-note-btn,
.view-pdf-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border: 1px solid var(--outline-variant);
  border-radius: 8px;
  padding: 5px 14px;
  font: inherit;
  font-size: 13px;
  font-weight: 600;
  color: var(--on-surface-variant);
  background: var(--surface-container-lowest);
  cursor: pointer;
  transition: all 0.15s ease;
}
.view-note-btn:hover,
.view-pdf-btn:hover {
  background: var(--surface-container);
  border-color: var(--primary);
  color: var(--primary);
}
.view-note-btn:active,
.view-pdf-btn:active {
  transform: scale(0.97);
}

/* Done & Badges */
.eyebrow-inline {
  margin: 0;
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.14em;
  text-transform: uppercase;
  color: var(--muted-text);
}
.done-count {
  margin: 0;
  display: flex;
  align-items: baseline;
  gap: 6px;
}
.done-num {
  font-family: 'Manrope', sans-serif;
  font-size: 40px;
  font-weight: 700;
  letter-spacing: -0.03em;
  line-height: 1;
  color: var(--on-surface);
}

/* Tooltips */

.info-trigger {
  position: absolute;
  bottom: 24px;
  right: 24px;
  z-index: 50;
  display: inline-flex;
}
.info-btn {
  width: 28px;
  height: 28px;
  border: 0;
  border-radius: 50%;
  background: color-mix(in srgb, var(--on-surface) 6%, transparent);
  color: var(--muted-text);
  cursor: help;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: all 0.15s ease;
}
.info-btn:hover {
  background: color-mix(in srgb, var(--on-surface) 10%, transparent);
  color: var(--on-surface);
}
.info-tooltip {
  position: absolute;
  bottom: calc(100% + 12px);
  right: 0;
  width: 280px;
  background: var(--surface-container-lowest);
  border: 1px solid var(--outline-variant);
  border-radius: 12px;
  padding: 16px;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.12);
  z-index: 100;
}
.tooltip-title {
  margin: 0 0 12px;
  font-size: 12px;
  font-weight: 700;
  letter-spacing: 0.08em;
  text-transform: uppercase;
  color: var(--muted-text);
}
.tooltip-items {
  display: grid;
  gap: 8px;
}
.tooltip-item {
  display: flex;
  gap: 10px;
  align-items: baseline;
}
.tooltip-key {
  font-size: 12px;
  font-weight: 700;
  padding: 2px 8px;
  border-radius: 6px;
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.tooltip-key kbd {
  display: inline-block;
  padding: 0 4px;
  font-size: 10px;
  font-weight: 700;
  font-family: inherit;
  background: color-mix(in srgb, var(--on-surface) 10%, transparent);
  border: 1px solid var(--outline-variant);
  border-radius: 3px;
  line-height: 1.4;
}
.tooltip-key.again,
.tooltip-key.suspend {
  background: color-mix(in srgb, #ef4444 14%, transparent);
  color: #dc2626;
}
.tooltip-key.hard {
  background: color-mix(in srgb, #f97316 14%, transparent);
  color: #ea580c;
}
.tooltip-key.good {
  background: color-mix(in srgb, #22c55e 14%, transparent);
  color: #16a34a;
}
.tooltip-key.easy {
  background: color-mix(in srgb, #8b5cf6 14%, transparent);
  color: #7c3aed;
}
.tooltip-desc {
  font-size: 12px;
  color: var(--muted-text);
  line-height: 1.4;
}
.tooltip-divider {
  height: 1px;
  background: var(--outline-variant);
  margin: 4px 0;
}
.tooltip-shortcuts-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  margin-top: 4px;
}
.tooltip-shortcut {
  font-size: 11px;
  color: var(--muted-text);
  text-align: left;
}
.tooltip-shortcut kbd {
  display: inline-block;
  padding: 2px 6px;
  font-family: inherit;
  font-size: 10px;
  font-weight: 700;
  background: var(--surface-container-low);
  border: 1px solid var(--outline-variant);
  border-radius: 4px;
}
.tooltip-enter-active,
.tooltip-leave-active {
  transition: all 0.2s ease;
}
.tooltip-enter-from,
.tooltip-leave-to {
  opacity: 0;
  transform: translateX(-50%) translateY(8px);
}

/* Responsive & Accessibility */
@media (max-width: 720px) {
  .card-face {
    padding: 24px 16px;
  }
  .card-text {
    font-size: 14px;
  }
  .config-panel__row {
    flex-direction: column;
    align-items: flex-start;
  }
}
@media (prefers-reduced-motion: reduce) {
  .card-inner {
    transition: none;
  }
  .tab-content {
    animation: none;
  }
}
</style>
