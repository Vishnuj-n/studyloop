import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { ref } from 'vue'
import Quiz from './Quiz.vue'
import * as appApi from '../services/appApi'

// Create a reactive query object to simulate changing URL queries dynamically
const routeQuery = ref({})

// Mock services/appApi
vi.mock('../services/appApi', () => ({
  activateTask: vi.fn(),
  getTask: vi.fn(),
  submitQuizAttempt: vi.fn(),
  getNotebooks: vi.fn(),
  generateQuizForPageRange: vi.fn(),
  generateFlashcards: vi.fn(),
  getUserSettings: vi.fn(),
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

describe('Quiz.vue Integration & State', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    routeQuery.value = {}
  })

  it('renders select notebook selector when no taskId is provided', async () => {
    appApi.getNotebooks.mockResolvedValue([{ id: 'nb-1', title: 'Calculus 101' }])

    const wrapper = mount(Quiz)
    await flushPromises()

    expect(wrapper.find('#quiz-notebook-select').exists()).toBe(true)
    expect(wrapper.find('option[value="nb-1"]').text()).toBe('Calculus 101')
  })

  it('loads quiz questions from active task when taskId query is present', async () => {
    routeQuery.value = { taskId: 'task-123' }

    appApi.getNotebooks.mockResolvedValue([])
    appApi.activateTask.mockResolvedValue({ error: null })
    appApi.getTask.mockResolvedValue({
      task: {
        id: 'task-123',
        task_type: 'QUIZ',
        payload_json: JSON.stringify({
          questions: [
            {
              id: 'q1',
              prompt: 'What is 2+2?',
              options: ['3', '4', '5'],
              correct_answer: '4',
            },
          ],
          passing_score: 100,
        }),
      },
    })

    const wrapper = mount(Quiz)
    await flushPromises()

    // Loading should finish
    expect(wrapper.find('.state-panel').exists()).toBe(false)
    expect(wrapper.text()).toContain('What is 2+2?')
    expect(wrapper.find('#quiz-submit-btn').attributes('disabled')).toBeDefined()
  })

  it('completes quiz submission and displays passed result', async () => {
    routeQuery.value = { task_id: 'task-123' }

    appApi.getNotebooks.mockResolvedValue([])
    appApi.activateTask.mockResolvedValue({ error: null })
    appApi.getTask.mockResolvedValue({
      task: {
        id: 'task-123',
        task_type: 'QUIZ',
        payload_json: JSON.stringify({
          questions: [
            {
              id: 'q1',
              prompt: 'Is testing good?',
              options: ['Yes', 'No'],
              correct_answer: 'Yes',
            },
          ],
          passing_score: 100,
        }),
      },
    })

    appApi.submitQuizAttempt.mockResolvedValue({
      result: {
        score: 100,
        passed: true,
        passing_score: 100,
        feedback: 'Excellent work!',
        flashcards_pending: false,
      },
    })

    const wrapper = mount(Quiz)
    await flushPromises()

    // Select the "Yes" radio button option
    const radio = wrapper.find('input[type="radio"][value="Yes"]')
    await radio.setValue(true)

    // Form should now allow submission
    const submitBtn = wrapper.find('#quiz-submit-btn')
    expect(submitBtn.element.disabled).toBe(false)

    await wrapper.find('form').trigger('submit.prevent')
    await flushPromises()

    expect(appApi.submitQuizAttempt).toHaveBeenCalledWith(
      'task-123',
      [{ question_id: 'q1', selected: 'Yes' }],
      ''
    )
    expect(wrapper.find('.result-panel').exists()).toBe(true)
    expect(wrapper.text()).toContain('Passed')
    expect(wrapper.text()).toContain('100%')
  })

  it('handles API error elegantly during quiz loading', async () => {
    routeQuery.value = { taskId: 'task-err' }

    appApi.getNotebooks.mockResolvedValue([])
    appApi.activateTask.mockResolvedValue({ error: 'System overload' })

    const wrapper = mount(Quiz)
    await flushPromises()

    expect(wrapper.find('.state-panel--error').exists()).toBe(true)
    expect(wrapper.find('.state-text').text()).toBe('System overload')
  })

  it('navigates to quiz-analysis with proper cluster payload when clicking Detailed Analysis button', async () => {
    routeQuery.value = { task_id: 'task-diag' }

    appApi.getNotebooks.mockResolvedValue([])
    appApi.activateTask.mockResolvedValue({ error: null })
    appApi.getTask.mockResolvedValue({
      task: {
        id: 'task-diag',
        task_type: 'QUIZ',
        notebook_id: 'nb-101',
        payload_json: JSON.stringify({
          questions: [
            {
              id: 'q1',
              prompt: 'Question 1',
              options: ['A', 'B'],
              correct_answer: 'A',
              source_page_start: 10,
            },
            {
              id: 'q2',
              prompt: 'Question 2',
              options: ['C', 'D'],
              correct_answer: 'D',
              source_page_start: 11,
            },
          ],
          passing_score: 70,
        }),
      },
    })

    appApi.submitQuizAttempt.mockResolvedValue({
      result: {
        task_id: 'task-diag',
        score: 50,
        passed: false,
        passing_score: 70,
        feedback: 'Need review',
      },
    })

    const wrapper = mount(Quiz)
    await flushPromises()

    // Answer Q1 correctly ('A') and Q2 incorrectly ('C')
    await wrapper.find('input[type="radio"][value="A"]').setValue(true)
    await wrapper.find('input[type="radio"][value="C"]').setValue(true)

    await wrapper.find('form').trigger('submit.prevent')
    await flushPromises()

    const analysisBtn = wrapper.find('.analysis-link-btn')
    expect(analysisBtn.exists()).toBe(true)

    await analysisBtn.trigger('click')
    await flushPromises()

    const storedData = JSON.parse(sessionStorage.getItem('studyloop_quiz_analysis') || '{}')
    expect(storedData.taskId).toBe('task-diag')
    expect(storedData.notebookId).toBe('nb-101')
    expect(storedData.clusters).toHaveLength(2)
    expect(pushMock).toHaveBeenCalledWith({
      path: '/quiz-analysis',
      query: { taskId: 'task-diag' },
    })
  })

  it('renders Teach-Back Check title, switches prompts, persists and clears draft in feynman_only mode', async () => {
    routeQuery.value = { taskId: 'task-feynman-1' }
    localStorage.setItem('feynman_draft_task-feynman-1', 'Saved draft explanation')

    appApi.getNotebooks.mockResolvedValue([])
    appApi.getUserSettings.mockResolvedValue({ quiz_synthesis_mode: 'viva' })
    appApi.activateTask.mockResolvedValue({ error: null })
    appApi.getTask.mockResolvedValue({
      task: {
        id: 'task-feynman-1',
        task_type: 'QUIZ',
        start_page: 1,
        end_page: 5,
        payload_json: JSON.stringify({
          mode: 'feynman_only',
          questions: [],
          passing_score: 70,
        }),
      },
    })

    const wrapper = mount(Quiz)
    await flushPromises()

    expect(wrapper.text()).toContain('Teach-Back Check')
    expect(wrapper.text()).toContain(
      "Assume you're teaching me this section from scratch—explain how it works in your own words."
    )

    const textarea = wrapper.find('.feynman-textarea')
    expect(textarea.exists()).toBe(true)
    expect(textarea.element.value).toBe('Saved draft explanation')

    // Switch prompt updates displayed prompt
    const switchBtn = wrapper.find('.switch-prompt-btn')
    expect(switchBtn.exists()).toBe(true)
    await switchBtn.trigger('click')
    expect(wrapper.text()).not.toContain(
      "Assume you're teaching me this section from scratch—explain how it works in your own words."
    )

    // Clearing input shows feynman_only footer hint and updates localStorage draft
    await textarea.setValue('')
    expect(wrapper.find('.footer-hint').text()).toBe('Explain the section in your own words to submit.')
    expect(wrapper.find('#quiz-submit-btn').element.disabled).toBe(true)
    expect(localStorage.getItem('feynman_draft_task-feynman-1')).toBe('')

    // Entering new text saves draft and enables submit
    await textarea.setValue('Updated explanation of the core mechanism.')
    expect(localStorage.getItem('feynman_draft_task-feynman-1')).toBe(
      'Updated explanation of the core mechanism.'
    )
    expect(wrapper.find('#quiz-submit-btn').element.disabled).toBe(false)

    // Submitting clears draft and hides % score line in results
    appApi.submitQuizAttempt.mockResolvedValue({
      result: {
        task_id: 'task-feynman-1',
        score: 100,
        passed: true,
        passing_score: 70,
        feedback: 'Strong work.',
        reflection_text: 'Updated explanation of the core mechanism.',
        reflection_feedback: {
          calibration: 'Solid Understanding',
          strengths: ['Clear explanation'],
          gaps: [],
          summary: 'Accurate mental model.',
        },
      },
    })

    await wrapper.find('form').trigger('submit.prevent')
    await flushPromises()

    expect(appApi.submitQuizAttempt).toHaveBeenCalledWith(
      'task-feynman-1',
      [],
      'Updated explanation of the core mechanism.'
    )
    expect(localStorage.getItem('feynman_draft_task-feynman-1')).toBeNull()
    expect(wrapper.find('.result-panel').exists()).toBe(true)
    expect(wrapper.find('.result-panel__score').exists()).toBe(false)
    expect(wrapper.find('.result-panel__analysis-action').exists()).toBe(false)
    expect(wrapper.find('.viva-challenge-card').exists()).toBe(false)
    expect(wrapper.text()).toContain('Passed')
    expect(wrapper.text()).toContain('Solid Understanding')
  })

  it('shows friendly finished notice instead of form when revisiting COMPLETED or FAILED task', async () => {
    routeQuery.value = { taskId: 'task-finished-1' }
    appApi.getNotebooks.mockResolvedValue([])
    appApi.getUserSettings.mockResolvedValue({ quiz_synthesis_mode: 'viva' })
    appApi.activateTask.mockResolvedValue({ error: 'ErrTaskNotPending' })
    appApi.getTask.mockResolvedValue({
      task: {
        id: 'task-finished-1',
        task_type: 'QUIZ',
        status: 'FAILED',
        payload_json: JSON.stringify({ mode: 'feynman_only', questions: [] }),
      },
    })

    const wrapper = mount(Quiz)
    await flushPromises()

    expect(wrapper.find('.state-panel--error').exists()).toBe(true)
    expect(wrapper.text()).toContain('This assessment is already finished — return to Dashboard.')
    expect(wrapper.find('.feynman-textarea').exists()).toBe(false)
  })
})
