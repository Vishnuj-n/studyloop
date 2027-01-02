import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import QuizRemediationPanel from './QuizRemediationPanel.vue'
import * as appApi from '../../services/appApi'

const mockPush = vi.fn()

vi.mock('vue-router', () => ({
  useRouter: () => ({
    push: mockPush,
  }),
}))

vi.mock('../../services/appApi', () => ({
  analyzeQuizFailure: vi.fn(),
}))

function makeWeakCluster(overrides = {}) {
  return {
    topicId: 'topic-1',
    topicTitle: 'Round Robin Scheduling',
    startPage: 10,
    endPage: 18,
    correctCount: 1,
    totalQuestions: 3,
    scorePercent: 33,
    passed: false,
    failedQuestions: [
      {
        prompt: 'What happens when a time quantum expires?',
        userAnswer: 'The process terminates',
        correctAnswer: 'The process is preempted and re-queued',
      },
    ],
    ...overrides,
  }
}

function makeMasteredCluster(overrides = {}) {
  return {
    topicId: 'topic-2',
    topicTitle: 'Memory Paging',
    startPage: 20,
    endPage: 28,
    correctCount: 3,
    totalQuestions: 3,
    scorePercent: 100,
    passed: true,
    failedQuestions: [],
    ...overrides,
  }
}

describe('QuizRemediationPanel.vue', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    Object.assign(navigator, {
      clipboard: {
        writeText: vi.fn().mockResolvedValue(),
      },
    })
  })

  it('wires all 3 remediation actions: Copy Socratic Prompt, Launch Socratic Tutor, Open Reader', async () => {
    const cluster = makeWeakCluster()
    const wrapper = mount(QuizRemediationPanel, {
      props: {
        notebookId: 'nb-123',
        clusters: [cluster],
        autoDiagnose: false,
      },
    })

    const buttons = wrapper.findAll('.action-card__buttons .remediation-btn')
    expect(buttons).toHaveLength(3)

    // 1. Copy Socratic Prompt
    await buttons[0].trigger('click')
    await flushPromises()
    expect(navigator.clipboard.writeText).toHaveBeenCalledTimes(1)
    const copiedText = navigator.clipboard.writeText.mock.calls[0][0]
    expect(copiedText).toContain('Round Robin Scheduling')
    expect(copiedText).toContain('What happens when a time quantum expires?')
    expect(copiedText).toContain('The process terminates')
    expect(buttons[0].text()).toContain('Copied Prompt')

    // 2. Launch Socratic Tutor
    await buttons[1].trigger('click')
    expect(mockPush).toHaveBeenCalledWith({
      path: '/tutor',
      query: {
        notebookId: 'nb-123',
        topicId: 'topic-1',
        prompt: expect.stringContaining('What happens when a time quantum expires?'),
      },
    })

    // 3. Open Reader (p. X)
    await buttons[2].trigger('click')
    expect(mockPush).toHaveBeenCalledWith({
      path: '/reader',
      query: {
        notebook_id: 'nb-123',
        topic_id: 'topic-1',
        page: 10,
      },
    })
  })

  it('auto-diagnoses on mount and refetches with book context when toggled', async () => {
    appApi.analyzeQuizFailure.mockResolvedValue({
      result: {
        core_misconception: 'Confused termination with preemption.',
        golden_rule: 'Expired quantum moves the process to the back of the ready queue.',
        actionable_tip: 'Trace a Gantt chart.',
      },
    })

    const wrapper = mount(QuizRemediationPanel, {
      props: {
        notebookId: 'nb-123',
        clusters: [makeWeakCluster()],
        autoDiagnose: true,
      },
    })
    await flushPromises()

    expect(appApi.analyzeQuizFailure).toHaveBeenCalledTimes(1)
    expect(appApi.analyzeQuizFailure).toHaveBeenCalledWith(
      'nb-123',
      '',
      10,
      18,
      expect.any(String),
      false
    )
    expect(wrapper.text()).toContain('Confused termination with preemption.')

    const checkbox = wrapper.find('.book-context-toggle input[type="checkbox"]')
    await checkbox.trigger('change')
    await flushPromises()

    expect(appApi.analyzeQuizFailure).toHaveBeenCalledTimes(2)
    expect(appApi.analyzeQuizFailure).toHaveBeenLastCalledWith(
      'nb-123',
      '',
      10,
      18,
      expect.any(String),
      true
    )
  })

  it('shows diagnostic error and allows retry', async () => {
    appApi.analyzeQuizFailure
      .mockResolvedValueOnce({ error: 'LLM timeout' })
      .mockResolvedValueOnce({
        result: {
          core_misconception: 'Recovered diagnosis.',
          golden_rule: 'Retry succeeded.',
          actionable_tip: '',
        },
      })

    const wrapper = mount(QuizRemediationPanel, {
      props: {
        notebookId: 'nb-123',
        clusters: [makeWeakCluster()],
        autoDiagnose: false,
      },
    })

    await wrapper.find('.diagnosis-cta-row .remediation-btn').trigger('click')
    await flushPromises()
    expect(wrapper.find('.diagnosis-error').text()).toContain('LLM timeout')

    await wrapper.find('.diagnosis-error .remediation-btn').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Recovered diagnosis.')
  })

  it('renders multi-chapter accuracy bars and filters action cards by chip', async () => {
    const wrapper = mount(QuizRemediationPanel, {
      props: {
        notebookId: 'nb-123',
        clusters: [makeWeakCluster(), makeMasteredCluster()],
        autoDiagnose: false,
      },
    })

    expect(wrapper.find('.chapter-overview').exists()).toBe(true)
    expect(wrapper.find('.chapter-overview__count').text()).toBe('1/2 Mastered')
    expect(wrapper.findAll('.action-card')).toHaveLength(1)

    const chips = wrapper.findAll('.filter-chip')
    expect(chips).toHaveLength(3)

    // Needs Attention keeps weak action card visible
    await chips[1].trigger('click')
    expect(wrapper.findAll('.action-card')).toHaveLength(1)

    // Mastered hides action cards
    await chips[2].trigger('click')
    expect(wrapper.findAll('.action-card')).toHaveLength(0)

    // All brings weak action card back
    await chips[0].trigger('click')
    expect(wrapper.findAll('.action-card')).toHaveLength(1)
  })
})
