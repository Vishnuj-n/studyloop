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
  analyzeQuizFailure: vi.fn(),
}))

const pushMock = vi.fn()
const replaceMock = vi.fn()

// Mock vue-router hooks
vi.mock('vue-router', () => ({
  useRoute: () => ({
    query: routeQuery.value,
  }),
  useRouter: () => ({
    push: pushMock,
    replace: replaceMock,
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

  it('renders inline remediation panel and chapter accuracy instead of navigating to quiz-analysis', async () => {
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

    appApi.analyzeQuizFailure.mockResolvedValue({
      result: {
        core_misconception: 'Test misconception',
        golden_rule: 'Test takeaway rule',
        actionable_tip: 'Test study advice',
      },
    })

    const wrapper = mount(Quiz)
    await flushPromises()

    // Answer Q1 correctly ('A') and Q2 incorrectly ('C')
    await wrapper.find('input[type="radio"][value="A"]').setValue(true)
    await wrapper.find('input[type="radio"][value="C"]').setValue(true)

    await wrapper.find('form').trigger('submit.prevent')
    await flushPromises()

    // Old separate analysis button is gone
    expect(wrapper.find('.analysis-link-btn').exists()).toBe(false)
    expect(pushMock).not.toHaveBeenCalled()

    // Missed question shown expanded, correct question collapsed
    expect(wrapper.text()).toContain('Missed Questions (1)')
    expect(wrapper.text()).toContain('Review 1 correct answer')

    // Inline AI Root-Cause Diagnosis auto-runs for failed queue quiz
    expect(appApi.analyzeQuizFailure).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('Test misconception')
    expect(wrapper.text()).toContain('Test takeaway rule')
    expect(wrapper.text()).toContain('Test study advice')

    // Multi-chapter real accuracy bars shown (no synthetic LLM percentages)
    expect(wrapper.text()).toContain('Chapter Accuracy')
    expect(wrapper.text()).toContain('1/2 Mastered')
  })

  it('redirects to /examiner when task payload mode is examiner_only', async () => {
    routeQuery.value = { taskId: 'task-examiner-1' }

    appApi.getNotebooks.mockResolvedValue([])
    appApi.getUserSettings.mockResolvedValue({ quiz_synthesis_mode: 'examiner_only' })
    appApi.activateTask.mockResolvedValue({ error: null })
    appApi.getTask.mockResolvedValue({
      task: {
        id: 'task-examiner-1',
        task_type: 'QUIZ',
        notebook_id: 'nb-42',
        start_page: 3,
        end_page: 7,
        payload_json: JSON.stringify({
          mode: 'examiner_only',
          questions: [],
          passing_score: 70,
        }),
      },
    })

    mount(Quiz)
    await flushPromises()

    expect(replaceMock).toHaveBeenCalledWith({
      path: '/examiner',
      query: {
        notebookID: 'nb-42',
        startPage: 3,
        endPage: 7,
        quizTaskId: 'task-examiner-1',
        autoGenerate: 'true',
      },
    })
  })

  it('shows friendly finished notice instead of form when revisiting COMPLETED or FAILED task', async () => {
    routeQuery.value = { taskId: 'task-finished-1' }
    appApi.getNotebooks.mockResolvedValue([])
    appApi.getUserSettings.mockResolvedValue({ quiz_synthesis_mode: 'quiz_only' })
    appApi.activateTask.mockResolvedValue({ error: 'ErrTaskNotPending' })
    appApi.getTask.mockResolvedValue({
      task: {
        id: 'task-finished-1',
        task_type: 'QUIZ',
        status: 'FAILED',
        payload_json: JSON.stringify({ mode: 'quiz_only', questions: [] }),
      },
    })

    const wrapper = mount(Quiz)
    await flushPromises()

    expect(wrapper.find('.state-panel--error').exists()).toBe(true)
    expect(wrapper.text()).toContain('This assessment is already finished — return to Dashboard.')
    expect(wrapper.find('.quiz-form').exists()).toBe(false)
  })
})
