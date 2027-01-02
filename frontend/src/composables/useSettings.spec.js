import { effectScope, nextTick, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { getUserSettings, updateUserSettings } from '../services/appApi'
import { useSettings } from './useSettings'

vi.mock('../services/appApi', () => ({
  getUserSettings: vi.fn(),
  updateUserSettings: vi.fn(),
}))

function baseSettings(overrides = {}) {
  return {
    max_flashcards_per_session: 30,
    study_start_time: '17:00',
    study_end_time: '18:00',
    study_slots_json: '[]',
    target_session_words: 3000,
    quiz_question_count: 8,
    quiz_passing_score: 70,
    default_remedial_strategy: 'FAST',
    tutor_style: 'socratic',
    preferred_language: 'english',
    ...overrides,
  }
}

describe('useSettings', () => {
  let scope
  let errorRef
  let successRef
  let composable

  beforeEach(() => {
    vi.useFakeTimers()
    vi.resetAllMocks()
    scope = effectScope()
    errorRef = ref('')
    successRef = ref('')
    composable = scope.run(() => useSettings(errorRef, successRef))
  })

  afterEach(() => {
    composable.cleanup()
    scope.stop()
    vi.useRealTimers()
  })

  async function initWith(overrides = {}) {
    getUserSettings.mockResolvedValue(baseSettings(overrides))
    const ok = await composable.loadSettings()
    expect(ok).toBe(true)
    await vi.advanceTimersByTimeAsync(50)
  }

  describe('loadSettings', () => {
    it('applies fallback defaults for missing fields and computes duration', async () => {
      getUserSettings.mockResolvedValue({
        max_flashcards_per_session: 25,
        study_start_time: '09:00',
        study_end_time: '10:30',
        study_slots_json: '[]',
      })

      const ok = await composable.loadSettings()

      expect(ok).toBe(true)
      expect(composable.loading.value).toBe(false)
      expect(composable.settings.value.default_remedial_strategy).toBe('FAST')
      expect(composable.settings.value.quiz_question_count).toBe(8)
      expect(composable.settings.value.quiz_passing_score).toBe(70)
      expect(composable.settings.value.tutor_style).toBe('socratic')
      expect(composable.settings.value.preferred_language).toBe('english')
      expect(composable.studyDuration.value).toBe('1h 30m')
    })

    it('returns false and sets errorRef when API returns an error', async () => {
      getUserSettings.mockResolvedValue({ error: 'Database locked' })

      const ok = await composable.loadSettings()

      expect(ok).toBe(false)
      expect(errorRef.value).toBe('Database locked')
      expect(composable.loading.value).toBe(false)
    })
  })

  describe('duration computation & presets', () => {
    it('sums valid multi-slot schedules and skips malformed/non-positive slots', async () => {
      await initWith({
        study_slots_json: JSON.stringify([
          { name: 'Morning', start: '08:00', end: '08:45' },
          { name: 'Invalid', start: '12:00', end: '11:00' },
          { name: 'Broken', start: 'bad', end: '13:00' },
          { name: 'Evening', start: '19:00', end: '20:15' },
        ]),
      })

      expect(composable.studyDuration.value).toBe('2 hours')
    })

    it('formats sub-hour, exact 1 hour, and empty inverted single-window durations', async () => {
      await initWith({ study_start_time: '10:00', study_end_time: '10:45' })
      expect(composable.studyDuration.value).toBe('45 min')

      composable.settings.value.study_end_time = '11:00'
      await nextTick()
      expect(composable.studyDuration.value).toBe('1 hour')

      composable.settings.value.study_end_time = '09:00'
      await nextTick()
      expect(composable.studyDuration.value).toBe('')
    })

    it('falls back to single window when study_slots_json is invalid JSON', async () => {
      await initWith({
        study_slots_json: '{not-json',
        study_start_time: '14:00',
        study_end_time: '14:30',
      })

      expect(composable.studyDuration.value).toBe('30 min')
    })

    it('applyDurationPreset wraps past midnight with zero-padded HH:MM', async () => {
      await initWith({ study_start_time: '23:30', study_end_time: '23:59' })

      composable.applyDurationPreset({ minutes: 60 })

      expect(composable.settings.value.study_end_time).toBe('00:30')
    })
  })

  describe('saveUserSettings validation & persistence', () => {
    it('is a no-op before initialization completes', async () => {
      await composable.saveUserSettings()
      expect(updateUserSettings).not.toHaveBeenCalled()
    })

    it.each([
      ['max_flashcards_per_session below 5', { max_flashcards_per_session: 4 }, 'Max flashcards per session must be between 5 and 200.'],
      ['max_flashcards_per_session above 200', { max_flashcards_per_session: 201 }, 'Max flashcards per session must be between 5 and 200.'],
      ['max_flashcards_per_session NaN', { max_flashcards_per_session: Number.NaN }, 'Max flashcards per session must be between 5 and 200.'],
      ['target_session_words below 1000', { target_session_words: 500 }, 'Target session words must be between 1000 and 20000 and a multiple of 500.'],
      ['target_session_words not multiple of 500', { target_session_words: 1250 }, 'Target session words must be between 1000 and 20000 and a multiple of 500.'],
      ['target_session_words above 20000', { target_session_words: 20500 }, 'Target session words must be between 1000 and 20000 and a multiple of 500.'],
      ['quiz_question_count below 3', { quiz_question_count: 2 }, 'Quiz question count must be between 3 and 15.'],
      ['quiz_question_count above 15', { quiz_question_count: 16 }, 'Quiz question count must be between 3 and 15.'],
      ['quiz_passing_score below 50', { quiz_passing_score: 49 }, 'Quiz passing score must be between 50% and 100%.'],
      ['quiz_passing_score above 100', { quiz_passing_score: 101 }, 'Quiz passing score must be between 50% and 100%.'],
      ['single-window start >= end', { study_start_time: '18:00', study_end_time: '18:00' }, 'Study start time must be strictly earlier than end time.'],
      [
        'multi-slot start >= end',
        { study_slots_json: JSON.stringify([{ name: 'Deep Work', start: '20:00', end: '19:00' }]) },
        'Schedule #1 (Deep Work) start time must be strictly earlier than end time.',
      ],
    ])('rejects %s without calling updateUserSettings', async (_label, patch, expectedError) => {
      await initWith(patch)

      await composable.saveUserSettings()

      expect(errorRef.value).toBe(expectedError)
      expect(updateUserSettings).not.toHaveBeenCalled()
      expect(composable.saving.value).toBe(false)
    })

    it('accepts boundary values and skipValidation bypass', async () => {
      updateUserSettings.mockResolvedValue({})
      await initWith({
        max_flashcards_per_session: 5,
        target_session_words: 0,
        quiz_question_count: 3,
        quiz_passing_score: 50,
      })

      await composable.saveUserSettings()
      expect(updateUserSettings).toHaveBeenCalledTimes(1)
      expect(errorRef.value).toBe('')

      composable.settings.value.max_flashcards_per_session = 1
      await composable.saveUserSettings(true)
      expect(updateUserSettings).toHaveBeenCalledTimes(2)
    })

    it('dispatches settings-updated event and auto-clears successRef after 4000ms', async () => {
      updateUserSettings.mockResolvedValue({})
      const eventSpy = vi.fn()
      window.addEventListener('settings-updated', eventSpy)
      await initWith()

      await composable.saveUserSettings()

      expect(successRef.value).toBe('Settings updated successfully.')
      expect(eventSpy).toHaveBeenCalledTimes(1)

      await vi.advanceTimersByTimeAsync(4000)
      expect(successRef.value).toBe('')
      window.removeEventListener('settings-updated', eventSpy)
    })

    it('handles API error objects and thrown rejections', async () => {
      await initWith()

      updateUserSettings.mockResolvedValueOnce({ error: 'Invalid token' })
      await composable.saveUserSettings()
      expect(errorRef.value).toBe('Invalid token')
      expect(composable.saving.value).toBe(false)

      updateUserSettings.mockRejectedValueOnce(new Error('Network down'))
      await composable.saveUserSettings()
      expect(errorRef.value).toBe('Network down')
      expect(composable.saving.value).toBe(false)
    })
  })

  describe('debounced auto-save watcher', () => {
    it('debounces rapid mutations into a single save after 800ms and respects cleanup()', async () => {
      updateUserSettings.mockResolvedValue({})
      await initWith()

      composable.settings.value.quiz_question_count = 10
      await nextTick()
      await vi.advanceTimersByTimeAsync(400)

      composable.settings.value.quiz_question_count = 12
      await nextTick()
      await vi.advanceTimersByTimeAsync(799)
      expect(updateUserSettings).not.toHaveBeenCalled()

      await vi.advanceTimersByTimeAsync(1)
      expect(updateUserSettings).toHaveBeenCalledTimes(1)

      composable.settings.value.quiz_question_count = 14
      await nextTick()
      composable.cleanup()
      await vi.advanceTimersByTimeAsync(1000)
      expect(updateUserSettings).toHaveBeenCalledTimes(1)
    })
  })
})
