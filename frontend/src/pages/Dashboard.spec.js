import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { ref } from 'vue'
import Dashboard from './Dashboard.vue'
import * as appApi from '../services/appApi'

const routeQuery = ref({})

// Mock services/appApi
// Dashboard.vue uses getDashboardOverview as the single data-loading call.
// Individual getTodayPlan/getProfiles/getUserSettings/getStreakState are imported
// but not called inside loadAgenda — they must still appear in the factory to
// satisfy Vitest 4 strict mock enforcement.
vi.mock('../services/appApi', () => ({
  getDashboardOverview: vi.fn(),
  getTodayPlan: vi.fn(),
  getProfiles: vi.fn(),
  getUserSettings: vi.fn(),
  updateUserSettings: vi.fn(),
  getProfileDailyPace: vi.fn(),
  retryFlashcardGeneration: vi.fn(),
  getAppEnv: vi.fn(),
  devForceSocraticRescue: vi.fn(),
  devForceFlashcardGenerate: vi.fn(),
  getNotebooks: vi.fn(),
  getFlashcardDueTimeline: vi.fn(),
  getGamificationState: vi.fn(),
}))

// Mock vue-router hooks
vi.mock('vue-router', () => ({
  useRoute: () => ({
    query: routeQuery.value,
  }),
  useRouter: () => ({
    push: vi.fn(),
    replace: vi.fn(),
  }),
}))

// Canonical overview response used by most tests
const baseSettings = {
  max_flashcards_per_session: 30,
  study_start_time: '17:00',
  study_end_time: '18:00',
  reminders_enabled: true,
  active_profile_id: 'prof-1',
  cloud_sync_url: '',
  cloud_api_token: '',
  theme: '',
  rag_enabled: false,
  rag_notebook_chapter: true,
  rag_entire_notebook: true,
  rag_queue_study: true,
  default_remedial_strategy: 'FAST',
  classroom_code: '',
  analytics_enabled: false,
  anonymous_user_id: '',
}

function makeOverview(overrides = {}) {
  return {
    settings: { ...baseSettings, ...overrides.settings },
    profiles: { profiles: [{ id: 'prof-1', name: 'John Doe' }], ...overrides.profiles },
    today_plan: {
      tasks: [],
      due_review_cards: 0,
      total_due_review_cards: 0,
      active_notebook_count: 0,
      ...overrides.today_plan,
    },
    streak_state: {
      current_streak: 2,
      longest_streak: 5,
      active_dates: [],
      today_completed: false,
      completed_today: 0,
      ...overrides.streak_state,
    },
  }
}

describe('Dashboard.vue Integration', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    routeQuery.value = {}

    appApi.getAppEnv.mockResolvedValue({ env: 'dev' })
    appApi.getProfileDailyPace.mockResolvedValue({ completed_today: 0, target_today: 10 })
    appApi.getFlashcardDueTimeline.mockResolvedValue({ timeline: [], error: null })
    appApi.updateUserSettings.mockResolvedValue({ error: null })
  })

  it('renders today tasks and study statistics correctly', async () => {
    appApi.getDashboardOverview.mockResolvedValue(
      makeOverview({
        today_plan: {
          tasks: [
            {
              id: 'task-1',
              task_type: 'READING',
              title: 'Introduction to Calculus',
              notebook_name: 'Calculus 1',
              start_page: 1,
              end_page: 15,
              action_type: 'start_reading',
            },
          ],
          due_review_cards: 5,
          total_due_review_cards: 5,
          active_notebook_count: 1,
        },
      })
    )

    const wrapper = mount(Dashboard)
    await flushPromises()

    expect(wrapper.find('.status-strip h1').text()).toBe("Today's Tasks")
    expect(wrapper.text()).toContain('Introduction to Calculus')
  })

  it('displays concept rescue banner when socratic task is present', async () => {
    appApi.getDashboardOverview.mockResolvedValue(
      makeOverview({
        today_plan: {
          tasks: [
            {
              id: 'task-2',
              task_type: 'SOCRATIC_REMEDIAL',
              action_type: 'socratic_remedial',
            },
          ],
          due_review_cards: 0,
        },
      })
    )

    const wrapper = mount(Dashboard)
    await flushPromises()

    expect(wrapper.find('.banner--rescue').exists()).toBe(true)
    expect(wrapper.find('.banner-title').text()).toBe('Concept Rescue Active')
  })

  it('renders completed sessions today count in telemetry widget', async () => {
    appApi.getProfileDailyPace.mockResolvedValue({
      has_deadline: true,
      sessions_per_day: 3,
      days_remaining: 10,
      daily_pace: 900,
    })
    appApi.getDashboardOverview.mockResolvedValue(
      makeOverview({
        streak_state: {
          current_streak: 3,
          longest_streak: 5,
          active_dates: ['2026-08-26'],
          today_completed: true,
          completed_today: 2,
        },
      })
    )

    const wrapper = mount(Dashboard)
    await flushPromises()

    const sessionPill = wrapper.find('.session-pill')
    expect(sessionPill.exists()).toBe(true)
    expect(sessionPill.text()).toContain('2 / 3 Reading Sessions Today')
  })

  it('hides redundant deadline pill when feasibility_status is DEADLINE_PASSED', async () => {
    appApi.getProfileDailyPace.mockResolvedValue({
      has_deadline: true,
      feasibility_status: 'DEADLINE_PASSED',
      days_remaining: 0,
      sessions_per_day: 2,
      daily_pace: 900,
    })
    appApi.getDashboardOverview.mockResolvedValue(makeOverview())

    const wrapper = mount(Dashboard)
    await flushPromises()

    expect(wrapper.find('.feasibility-pill').text()).toContain('Deadline passed')
    expect(wrapper.find('.deadline-pill').exists()).toBe(false)
  })

  it('shows 7-day pace comparison when feasibility_status is AT_RISK', async () => {
    appApi.getProfileDailyPace.mockResolvedValue({
      has_deadline: true,
      feasibility_status: 'AT_RISK',
      days_remaining: 5,
      current_daily_sessions: 0.5,
      required_daily_sessions: 2,
      daily_pace: 900,
    })
    appApi.getDashboardOverview.mockResolvedValue(makeOverview())

    const wrapper = mount(Dashboard)
    await flushPromises()

    expect(wrapper.find('.feasibility-pill').text()).toContain('Behind · 0.5/d vs 2')
    expect(wrapper.find('.deadline-pill').text()).toContain('5d left')
  })

  it('shows Due today without duplicate deadline pill when days_remaining is 0', async () => {
    appApi.getProfileDailyPace.mockResolvedValue({
      has_deadline: true,
      feasibility_status: 'AT_RISK',
      days_remaining: 0,
      required_daily_sessions: 2,
      daily_pace: 900,
    })
    appApi.getDashboardOverview.mockResolvedValue(makeOverview())

    const wrapper = mount(Dashboard)
    await flushPromises()

    expect(wrapper.find('.feasibility-pill').text()).toContain('Due today')
    expect(wrapper.find('.deadline-pill').exists()).toBe(false)
  })

  it('shows days early when ON_TRACK with positive days_gap', async () => {
    appApi.getProfileDailyPace.mockResolvedValue({
      has_deadline: true,
      feasibility_status: 'ON_TRACK',
      days_remaining: 10,
      days_gap: 3,
      required_daily_sessions: 1,
      daily_pace: 500,
    })
    appApi.getDashboardOverview.mockResolvedValue(makeOverview())

    const wrapper = mount(Dashboard)
    await flushPromises()

    expect(wrapper.find('.feasibility-pill').text()).toContain('On track · 3d early')
    expect(wrapper.find('.deadline-pill').text()).toContain('10d left')
  })

  it('reloads agenda when profile-switched or settings-updated is dispatched', async () => {
    appApi.getDashboardOverview.mockResolvedValue(makeOverview())
    const wrapper = mount(Dashboard)
    await flushPromises()

    const initialCallCount = appApi.getDashboardOverview.mock.calls.length
    expect(initialCallCount).toBeGreaterThanOrEqual(1)

    const callsBefore = appApi.getDashboardOverview.mock.calls.length

    // Trigger external profile switch event
    window.dispatchEvent(new CustomEvent('profile-switched', { detail: { profileId: 'prof-2' } }))
    await flushPromises()

    expect(appApi.getDashboardOverview.mock.calls.length).toBeGreaterThan(callsBefore)

    const callsBeforeSettings = appApi.getDashboardOverview.mock.calls.length
    // Trigger settings-updated event
    window.dispatchEvent(new CustomEvent('settings-updated'))
    await flushPromises()

    expect(appApi.getDashboardOverview.mock.calls.length).toBeGreaterThan(callsBeforeSettings)

    wrapper.unmount()
  })
})