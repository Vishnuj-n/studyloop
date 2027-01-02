import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import Onboarding from './Onboarding.vue'
import * as appApi from '../services/appApi'

const mockPush = vi.fn()
vi.mock('vue-router', () => ({
  useRouter: () => ({ push: mockPush }),
}))

const eventHandlers = {}
vi.mock('@wailsio/runtime', () => ({
  Events: {
    On: vi.fn((event, cb) => {
      eventHandlers[event] = cb
    }),
    Off: vi.fn((event) => {
      delete eventHandlers[event]
    }),
  },
}))

vi.mock('../services/appApi', () => ({
  createProfile: vi.fn(),
  updateUserSettings: vi.fn(),
  initializeRAG: vi.fn(),
  updateLLMSettings: vi.fn(),
  saveLLMAPIKey: vi.fn(),
  getLLMProviderPreset: vi.fn(),
  testLLMConnection: vi.fn(),
  openURLInBrowser: vi.fn(),
}))

function mountOnboarding() {
  return mount(Onboarding, {
    global: {
      stubs: {
        BaseIcon: true,
      },
    },
  })
}

async function fillStep1(wrapper, { language = 'kannada', theme = 'light-classic' } = {}) {
  await wrapper.find('#profile-name').setValue('UPSC Prep')
  await wrapper.find('#profile-deadline').setValue('2027-06-01')
  await wrapper.find('#study-language').setValue(language)
  const themeButtons = wrapper.findAll('.theme-card')
  if (theme === 'light-classic') {
    await themeButtons[1].trigger('click')
  } else {
    await themeButtons[0].trigger('click')
  }
}

describe('Onboarding.vue', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    document.documentElement.removeAttribute('data-theme')
    document.documentElement.classList.remove('theme-switching')
    appApi.updateLLMSettings.mockResolvedValue({ ok: true })
    appApi.saveLLMAPIKey.mockResolvedValue({ ok: true })
    appApi.createProfile.mockResolvedValue({ profile: { id: 'prof-1', name: 'UPSC Prep' } })
    appApi.updateUserSettings.mockResolvedValue({ ok: true })
    appApi.initializeRAG.mockResolvedValue({ ok: true })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('applies theme immediately and keeps Next Step disabled until Step 1 is valid', async () => {
    const wrapper = mountOnboarding()
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark-gruvbox')

    const nextBtn = wrapper.find('.action-button')
    expect(nextBtn.attributes('disabled')).toBeDefined()

    await fillStep1(wrapper, { language: 'hindi', theme: 'light-classic' })

    expect(document.documentElement.getAttribute('data-theme')).toBe('light-classic')
    expect(localStorage.getItem('app-theme')).toBe('light-classic')
    expect(nextBtn.attributes('disabled')).toBeUndefined()
  })

  it('advances from Step 2 to Step 3 (Smart Textbook Search) after saving LLM settings', async () => {
    const wrapper = mountOnboarding()
    await fillStep1(wrapper)
    await wrapper.find('.action-button').trigger('click')

    expect(wrapper.find('h2').text()).toBe('2. AI Setup')

    await wrapper.find('#llm-api-key').setValue('gsk_test_key')
    await wrapper.find('.action-button').trigger('click')
    await flushPromises()

    expect(appApi.updateLLMSettings).toHaveBeenCalledTimes(1)
    expect(appApi.saveLLMAPIKey).toHaveBeenCalledWith('fast', 'gsk_test_key')
    expect(wrapper.find('h2').text()).toBe('3. Smart Textbook Search')
  })

  it('persists preferred_language and theme on Finish Setup and navigates to /dashboard', async () => {
    const wrapper = mountOnboarding()
    await fillStep1(wrapper, { language: 'kannada', theme: 'light-classic' })
    await wrapper.find('.action-button').trigger('click')

    await wrapper.find('.action-button').trigger('click')
    await flushPromises()

    // Select "Skip for Now" on Step 3
    const skipRadio = wrapper.findAll('input[type="radio"]')[1]
    await skipRadio.setValue()

    await wrapper.find('.action-button').trigger('click')
    await flushPromises()

    expect(appApi.createProfile).toHaveBeenCalledWith('UPSC Prep', '2027-06-01')
    expect(appApi.updateUserSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        active_profile_id: 'prof-1',
        theme: 'light-classic',
        preferred_language: 'kannada',
        rag_enabled: false,
      })
    )
    expect(mockPush).toHaveBeenCalledWith('/dashboard')
  })

  it('completes onboarding automatically after RAG setup reports ready', async () => {
    vi.useFakeTimers()
    const wrapper = mountOnboarding()
    await fillStep1(wrapper)
    await wrapper.find('.action-button').trigger('click')

    await wrapper.find('.action-button').trigger('click')
    await flushPromises()

    // Click "Enable & Finish"
    await wrapper.find('.action-button').trigger('click')
    await flushPromises()

    expect(appApi.initializeRAG).toHaveBeenCalledTimes(1)
    expect(typeof eventHandlers['rag-setup-progress']).toBe('function')

    eventHandlers['rag-setup-progress']({
      status: 'ready',
      percent: 100,
      message: 'Ready',
    })

    await vi.advanceTimersByTimeAsync(1000)
    await flushPromises()

    expect(appApi.updateUserSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        rag_enabled: true,
      })
    )
    expect(mockPush).toHaveBeenCalledWith('/dashboard')
  })
})
