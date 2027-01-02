import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { ref } from 'vue'
import Flashcards from './Flashcards.vue'
import * as appApi from '../services/appApi'

const routeQuery = ref({})

// Mock services/appApi
vi.mock('../services/appApi', () => ({
  activateTask: vi.fn(),
  completeReviewSession: vi.fn(),
  getNotebooks: vi.fn(),
  generateManualFlashcards: vi.fn(),
  getReviewSession: vi.fn(),
  recordCardReview: vi.fn(),
  getUserSettings: vi.fn(),
  getNotebookTopicTree: vi.fn().mockResolvedValue([]),
  getTopicStudyNoteSlots: vi.fn().mockResolvedValue({ slots: [] }),
  getFlashcardsDeckOverview: vi.fn().mockResolvedValue({ metrics: {}, notebooks: [] }),
  toggleCardSuspension: vi.fn().mockResolvedValue({ ok: true }),
  toggleNotebookCards: vi.fn().mockResolvedValue({ ok: true }),
  deleteFlashcard: vi.fn().mockResolvedValue({ ok: true }),
}))

const pushMock = vi.fn()

// Mock vue-router hooks
vi.mock('vue-router', () => ({
  useRoute: () => ({
    query: routeQuery.value,
  }),
  useRouter: () => ({
    push: pushMock,
  }),
}))

describe('Flashcards.vue Integration', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    routeQuery.value = {}
  })

  it('loads notebooks and renders config panel by default', async () => {
    appApi.getNotebooks.mockResolvedValue([{ id: 'nb-1', title: 'Calculus 101' }])

    const wrapper = mount(Flashcards)
    await flushPromises()

    expect(wrapper.find('#fc-notebook-select').exists()).toBe(true)
    expect(wrapper.find('#fc-generate-btn').exists()).toBe(true)
  })

  it('runs comprehensive flashcard generation and reviews cards', async () => {
    appApi.getNotebooks.mockResolvedValue([{ id: 'nb-1', title: 'Calculus 101' }])
    appApi.generateManualFlashcards.mockResolvedValue({
      cards: [{ id: 'fc-1', prompt: 'Derivative of x^2?', answer: '2x' }],
    })

    const wrapper = mount(Flashcards)
    await flushPromises()

    // Select notebook and input page range
    await wrapper.find('#fc-notebook-select').setValue('nb-1')
    await wrapper.find('#fc-generate-btn').trigger('click')
    await flushPromises()

    // Review session should be active
    expect(wrapper.find('.review-session').exists()).toBe(true)
    expect(wrapper.text()).toContain('Derivative of x^2?')
    expect(wrapper.find('.flashcard').classes()).not.toContain('flipped')

    // Click "Show Answer"
    await wrapper.find('#fc-reveal-btn').trigger('click')
    expect(wrapper.find('.flashcard').classes()).toContain('flipped')
    expect(wrapper.text()).toContain('2x')

    // Click Good rating
    await wrapper.find('#fc-rate-good').trigger('click')
    await flushPromises()

    // Completed session panel
    expect(wrapper.find('.done-panel').exists()).toBe(true)
    expect(wrapper.text()).toContain('1 card reviewed')
  })

  it('handles keyboard shortcuts: Space toggles question/answer, Enter is ignored, 1-4 rates', async () => {
    appApi.getNotebooks.mockResolvedValue([{ id: 'nb-1', title: 'Calculus 101' }])
    appApi.generateManualFlashcards.mockResolvedValue({
      cards: [{ id: 'fc-1', prompt: 'Prompt 1', answer: 'Answer 1' }],
    })
    appApi.recordCardReview.mockResolvedValue({ ok: true })

    const wrapper = mount(Flashcards)
    await flushPromises()

    await wrapper.find('#fc-notebook-select').setValue('nb-1')
    await wrapper.find('#fc-generate-btn').trigger('click')
    await flushPromises()

    expect(wrapper.find('.flashcard').classes()).not.toContain('flipped')

    // Pressing Enter should do nothing
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }))
    await flushPromises()
    expect(wrapper.find('.flashcard').classes()).not.toContain('flipped')

    // Pressing Space should flip to Answer
    window.dispatchEvent(new KeyboardEvent('keydown', { key: ' ' }))
    await flushPromises()
    expect(wrapper.find('.flashcard').classes()).toContain('flipped')

    // Pressing Space again should flip back to Question
    window.dispatchEvent(new KeyboardEvent('keydown', { key: ' ' }))
    await flushPromises()
    expect(wrapper.find('.flashcard').classes()).not.toContain('flipped')

    // Flip again with Space to answer side
    window.dispatchEvent(new KeyboardEvent('keydown', { key: ' ' }))
    await flushPromises()
    expect(wrapper.find('.flashcard').classes()).toContain('flipped')

    // Pressing 3 (Good) should rate and advance
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '3' }))
    await flushPromises()

    expect(wrapper.find('.done-panel').exists()).toBe(true)
  })

  it('renders View in PDF button on back face when card.page exists and navigates to reader', async () => {
    appApi.getNotebooks.mockResolvedValue([{ id: 'nb-1', title: 'Calculus 101' }])
    appApi.getNotebookTopicTree.mockResolvedValue([
      {
        notebook_id: 'nb-1',
        title: 'Calculus 101',
        topics: [
          { topic_id: 'top-1', title: 'Derivatives', start_page: 30, end_page: 55 },
        ],
      },
    ])
    appApi.generateManualFlashcards.mockResolvedValue({
      cards: [{ id: 'fc-1', prompt: 'Derivative of sin(x)?', answer: 'cos(x)', page: 42, topic_id: 'top-1' }],
    })
    routeQuery.value = { taskId: 'task-review-99', notebookId: 'nb-1' }

    const wrapper = mount(Flashcards)
    await flushPromises()

    await wrapper.find('#fc-notebook-select').setValue('nb-1')
    await wrapper.find('#fc-generate-btn').trigger('click')
    await flushPromises()

    // Flip to answer
    await wrapper.find('#fc-reveal-btn').trigger('click')
    expect(wrapper.find('.flashcard').classes()).toContain('flipped')

    // PDF button should exist on the back face
    const pdfBtn = wrapper.find('.view-pdf-btn')
    expect(pdfBtn.exists()).toBe(true)
    expect(pdfBtn.text()).toContain('p. 42 ↗')

    // Click it and verify navigation includes reading session bounds
    await pdfBtn.trigger('click')
    await flushPromises()
    expect(pushMock).toHaveBeenCalledWith({
      path: '/reader',
      query: {
        notebookId: 'nb-1',
        topicId: 'top-1',
        page: 42,
        sessionStart: 30,
        sessionEnd: 55,
        from: 'flashcards',
        flashcardTaskId: 'task-review-99',
      },
    })
  })

  it('matches bounded reading session slot (e.g. 84 to 90) rather than whole chapter (84 to 100)', async () => {
    appApi.getNotebooks.mockResolvedValue([{ id: 'nb-1', title: 'Calculus 101' }])
    appApi.getNotebookTopicTree.mockResolvedValue([
      {
        notebook_id: 'nb-1',
        title: 'Calculus 101',
        topics: [
          { topic_id: 'top-1', title: 'Chapter 4', start_page: 84, end_page: 100 },
        ],
      },
    ])
    appApi.getTopicStudyNoteSlots.mockResolvedValue({
      slots: [
        { start_page: 84, end_page: 90 },
        { start_page: 91, end_page: 100 },
      ],
    })
    appApi.generateManualFlashcards.mockResolvedValue({
      cards: [{ id: 'fc-1', prompt: 'Q', answer: 'A', page: 85, topic_id: 'top-1' }],
    })
    routeQuery.value = { taskId: 'task-review-99', notebookId: 'nb-1' }

    const wrapper = mount(Flashcards)
    await flushPromises()

    await wrapper.find('#fc-notebook-select').setValue('nb-1')
    await wrapper.find('#fc-generate-btn').trigger('click')
    await flushPromises()

    // Flip to answer
    await wrapper.find('#fc-reveal-btn').trigger('click')
    const pdfBtn = wrapper.find('.view-pdf-btn')
    expect(pdfBtn.text()).toContain('p. 85 ↗')

    await pdfBtn.trigger('click')
    await flushPromises()

    expect(pushMock).toHaveBeenCalledWith({
      path: '/reader',
      query: {
        notebookId: 'nb-1',
        topicId: 'top-1',
        page: 85,
        sessionStart: 84,
        sessionEnd: 90,
        from: 'flashcards',
        flashcardTaskId: 'task-review-99',
      },
    })
  })

  it('does not render config panel while loading queue session from taskId query', async () => {
    appApi.getNotebooks.mockResolvedValue([{ id: 'nb-1', title: 'Calculus 101' }])
    let resolveReviewSession
    const reviewSessionPromise = new Promise((resolve) => {
      resolveReviewSession = resolve
    })
    appApi.activateTask.mockResolvedValue({ ok: true })
    appApi.getReviewSession.mockImplementation(() => reviewSessionPromise)
    routeQuery.value = { taskId: 'task-review-due', notebookId: 'nb-1' }

    const wrapper = mount(Flashcards)

    // Synchronously check on initial mount before session resolves:
    expect(wrapper.find('.config-panel').exists()).toBe(false)
    expect(wrapper.find('.state-panel').exists()).toBe(true)
    expect(wrapper.text()).toContain('Loading review session')

    // Resolve queue session
    resolveReviewSession({
      session: {
        task: { id: 'task-review-due', notebook_id: 'nb-1' },
        cards: [{ id: 'fc-due-1', prompt: 'What is FSRS?', answer: 'Free Spaced Repetition Scheduler' }],
        next_pending_idx: 0,
        remaining: 1,
      },
    })
    await flushPromises()

    // Config panel should still never be rendered; review session should be active
    expect(wrapper.find('.config-panel').exists()).toBe(false)
    expect(wrapper.find('.state-panel').exists()).toBe(false)
    expect(wrapper.find('.review-session').exists()).toBe(true)
    expect(wrapper.text()).toContain('What is FSRS?')
  })

  it('re-queues card on Again rating in queue mode without decrementing remaining or completing session', async () => {
    appApi.getNotebooks.mockResolvedValue([{ id: 'nb-1', title: 'Calculus 101' }])
    appApi.activateTask.mockResolvedValue({ ok: true })
    appApi.recordCardReview.mockResolvedValue({ remaining: 2 })
    appApi.completeReviewSession.mockResolvedValue({ ok: true })
    appApi.getReviewSession.mockResolvedValue({
      session: {
        task: { id: 'task-again-1', notebook_id: 'nb-1' },
        cards: [
          { card_id: 'c1', prompt: 'Card One', answer: 'Answer One', status: 'pending' },
          { card_id: 'c2', prompt: 'Card Two', answer: 'Answer Two', status: 'pending' },
        ],
        next_pending_idx: 0,
        remaining: 2,
      },
    })
    routeQuery.value = { taskId: 'task-again-1', notebookId: 'nb-1' }

    const wrapper = mount(Flashcards)
    await flushPromises()

    expect(wrapper.text()).toContain('Card One')
    expect(wrapper.text()).toContain('2 remaining')

    // Rate first card Again: should move to Card Two, keep 2 remaining
    await wrapper.find('#fc-reveal-btn').trigger('click')
    await wrapper.find('#fc-rate-again').trigger('click')
    await flushPromises()

    expect(appApi.recordCardReview).toHaveBeenCalledWith('task-again-1', 'c1', 1)
    expect(appApi.completeReviewSession).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Card Two')
    expect(wrapper.text()).toContain('2 remaining')

    // Rate Card Two Good: should show re-queued Card One, 1 remaining
    appApi.recordCardReview.mockResolvedValueOnce({ remaining: 1 })
    await wrapper.find('#fc-reveal-btn').trigger('click')
    await wrapper.find('#fc-rate-good').trigger('click')
    await flushPromises()

    expect(appApi.recordCardReview).toHaveBeenLastCalledWith('task-again-1', 'c2', 3)
    expect(appApi.completeReviewSession).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Card One')
    expect(wrapper.text()).toContain('1 remaining')

    // Rate last remaining card (Card One) Again: must NOT complete session
    appApi.recordCardReview.mockResolvedValueOnce({ remaining: 1 })
    await wrapper.find('#fc-reveal-btn').trigger('click')
    await wrapper.find('#fc-rate-again').trigger('click')
    await flushPromises()

    expect(appApi.recordCardReview).toHaveBeenLastCalledWith('task-again-1', 'c1', 1)
    expect(appApi.completeReviewSession).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Card One')
    expect(wrapper.text()).toContain('1 remaining')

    // Rate Card One Good: now completes the session
    appApi.recordCardReview.mockResolvedValueOnce({ remaining: 0 })
    await wrapper.find('#fc-reveal-btn').trigger('click')
    await wrapper.find('#fc-rate-good').trigger('click')
    await flushPromises()

    expect(appApi.recordCardReview).toHaveBeenLastCalledWith('task-again-1', 'c1', 3)
    expect(appApi.completeReviewSession).toHaveBeenCalledWith('task-again-1')
  })

  it('does not advance or unflip card when recordCardReview returns an error', async () => {
    appApi.getNotebooks.mockResolvedValue([{ id: 'nb-1', title: 'Calculus 101' }])
    appApi.activateTask.mockResolvedValue({ ok: true })
    appApi.recordCardReview.mockResolvedValue({ error: 'database locked' })
    appApi.getReviewSession.mockResolvedValue({
      session: {
        task: { id: 'task-err-1', notebook_id: 'nb-1' },
        cards: [
          { card_id: 'c1', prompt: 'Card One', answer: 'Answer One', status: 'pending' },
          { card_id: 'c2', prompt: 'Card Two', answer: 'Answer Two', status: 'pending' },
        ],
        next_pending_idx: 0,
        remaining: 2,
      },
    })
    routeQuery.value = { taskId: 'task-err-1', notebookId: 'nb-1' }

    const wrapper = mount(Flashcards)
    await flushPromises()

    await wrapper.find('#fc-reveal-btn').trigger('click')
    expect(wrapper.find('.flashcard').classes()).toContain('flipped')

    await wrapper.find('#fc-rate-good').trigger('click')
    await flushPromises()

    // Card must stay on screen, flipped, with remaining count unchanged and error shown
    expect(wrapper.text()).toContain('Card One')
    expect(wrapper.text()).toContain('2 remaining')
    expect(wrapper.text()).toContain('database locked')
    expect(wrapper.find('.flashcard').classes()).toContain('flipped')
  })

  it('provides accessible labels for suspend buttons and keyboard/click toggle for shortcut guide', async () => {
    appApi.getNotebooks.mockResolvedValue([{ id: 'nb-1', title: 'Calculus 101' }])
    appApi.activateTask.mockResolvedValue({ ok: true })
    appApi.getReviewSession.mockResolvedValue({
      session: {
        task: { id: 'task-a11y-1', notebook_id: 'nb-1' },
        cards: [{ card_id: 'c1', prompt: 'Q1', answer: 'A1', status: 'pending' }],
        next_pending_idx: 0,
        remaining: 1,
      },
    })
    routeQuery.value = { taskId: 'task-a11y-1', notebookId: 'nb-1' }

    const wrapper = mount(Flashcards)
    await flushPromises()

    const suspendBtns = wrapper.findAll('.suspend-btn')
    expect(suspendBtns.length).toBeGreaterThanOrEqual(2)
    for (const btn of suspendBtns) {
      expect(btn.attributes('aria-label')).toBe('Suspend card')
    }

    const infoBtn = wrapper.find('.info-btn')
    expect(infoBtn.attributes('aria-expanded')).toBe('false')
    expect(wrapper.find('.info-tooltip').exists()).toBe(false)

    await infoBtn.trigger('click')
    expect(infoBtn.attributes('aria-expanded')).toBe('true')
    expect(wrapper.find('.info-tooltip').exists()).toBe(true)

    await infoBtn.trigger('keydown', { key: 'Escape' })
    expect(infoBtn.attributes('aria-expanded')).toBe('false')
    expect(wrapper.find('.info-tooltip').exists()).toBe(false)
  })
})

