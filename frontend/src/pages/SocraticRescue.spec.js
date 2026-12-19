import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { ref } from 'vue'
import SocraticRescue from './SocraticRescue.vue'
import * as appApi from '../services/appApi'

const routeQuery = ref({})
const mockPush = vi.fn()
const mockReplace = vi.fn()

// Mock services/appApi
vi.mock('../services/appApi', () => ({
  getTopicSectionsContent: vi.fn(),
  completeRescue: vi.fn(),
  getTaskContext: vi.fn(),
  activateTask: vi.fn(),
}))

// Mock vue-router hooks
vi.mock('vue-router', () => ({
  useRoute: () => ({
    query: routeQuery.value,
  }),
  useRouter: () => ({
    push: mockPush,
    replace: mockReplace,
  }),
}))

describe('SocraticRescue.vue Integration', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    routeQuery.value = {
      topicId: 'topic-123',
      taskId: 'task-456',
      startPage: '1',
      endPage: '10',
    }

    // Mock clipboard
    Object.assign(navigator, {
      clipboard: {
        writeText: vi.fn().mockResolvedValue(),
      },
    })

    // Mock getTaskContext
    appApi.getTaskContext.mockResolvedValue({
      task: {
        id: 'task-456',
        topic_id: 'topic-123',
        notebook_id: 'notebook-789',
        start_page: 1,
        end_page: 10,
      },
      external_prompt: 'Socratic Prompt text for AI tutoring.',
    })

    appApi.activateTask.mockResolvedValue({ error: null })
  })

  it('loads source material and displays generated socratic prompt in summary and preview', async () => {
    appApi.getTopicSectionsContent.mockResolvedValue({
      content: 'DeepMind builds AI agents.',
    })

    const wrapper = mount(SocraticRescue)
    await flushPromises()

    expect(appApi.getTaskContext).toHaveBeenCalledWith('task-456')
    expect(appApi.activateTask).toHaveBeenCalledWith('task-456')
    expect(appApi.getTopicSectionsContent).toHaveBeenCalledWith('topic-123', 'notebook-789')
    expect(wrapper.find('.summary-package-box').exists()).toBe(true)

    // Verify native details preview element
    const textarea = wrapper.find('.raw-prompt-preview')
    expect(textarea.exists()).toBe(true)
    expect(textarea.element.value).toContain('Socratic Prompt text for AI tutoring.')
  })

  it('completes socratic rescue session when user clicks I completed the session', async () => {
    appApi.getTopicSectionsContent.mockResolvedValue({ content: '' })
    appApi.completeRescue.mockResolvedValue({ error: null })

    const wrapper = mount(SocraticRescue)
    await flushPromises()

    const completeBtn = wrapper.find('.complete-btn')
    await completeBtn.trigger('click')
    await flushPromises()

    expect(appApi.completeRescue).toHaveBeenCalledWith('task-456')
  })

  it('shows error if missing required query params', async () => {
    routeQuery.value = {} // Empty query parameters

    const wrapper = mount(SocraticRescue)
    await flushPromises()

    expect(wrapper.find('.error-state').exists()).toBe(true)
    expect(wrapper.find('.error-msg').text()).toContain('Missing required route context')
  })

  it('resumes straight into in-app tutor when already chosen for this task', async () => {
    localStorage.setItem('rescue_mode_task-456', 'in_app')

    mount(SocraticRescue)
    await flushPromises()

    expect(mockReplace).toHaveBeenCalledWith({
      path: '/tutor',
      query: {
        notebook_id: 'notebook-789',
        topic_id: 'topic-123',
        taskId: 'task-456',
      },
    })
  })
})
