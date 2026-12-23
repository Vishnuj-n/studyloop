import { effectScope, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { generateStudyNoteForRange, getTopicStudyNoteSlots, updateStudyNote } from '../services/appApi'
import { useStudyNotes } from './useStudyNotes'

vi.mock('../services/appApi', () => ({
  createStudyNote: vi.fn(),
  generateStudyNoteForRange: vi.fn(),
  getTopicStudyNoteSlots: vi.fn(),
  updateStudyNote: vi.fn(),
}))

const firstSlot = { topic_id: 'first', start_page: 0, end_page: 12 }
const secondSlot = { ...firstSlot, topic_id: 'second' }

describe('useStudyNotes', () => {
  let scope
  let selected
  let notesMap
  let notes

  beforeEach(() => {
    vi.resetAllMocks()
    scope = effectScope()
    selected = ref(firstSlot.topic_id)
    notesMap = ref({})
    notes = scope.run(() => useStudyNotes(selected, notesMap))
  })

  afterEach(() => {
    scope.stop()
    vi.useRealTimers()
  })

  it('stops generation when the draft save returns an error', async () => {
    updateStudyNote.mockResolvedValue({ error: 'Write failed' })
    await expect(
      notes.generateNote(firstSlot, 'book-1', () => notes.saveNote(firstSlot, 'Draft')),
    ).rejects.toThrow('Write failed')
    expect(generateStudyNoteForRange).not.toHaveBeenCalled()
    expect(notes.isSlotGenerating(firstSlot)).toBe(false)
  })

  it('tracks matching page ranges independently and updates both sidebar entries', async () => {
    let finishFirst
    let finishSecond
    generateStudyNoteForRange
      .mockImplementationOnce(() => new Promise((resolve) => { finishFirst = resolve }))
      .mockImplementationOnce(() => new Promise((resolve) => { finishSecond = resolve }))

    const first = notes.generateNote(firstSlot, 'book-1')
    expect(notes.isSlotGenerating(secondSlot)).toBe(false)
    selected.value = secondSlot.topic_id
    const second = notes.generateNote(secondSlot, 'book-2')

    const firstNote = { ...firstSlot, content: 'First note' }
    finishFirst({ note: firstNote })
    await first
    expect(notes.isSlotGenerating(firstSlot)).toBe(false)
    expect(notes.isSlotGenerating(secondSlot)).toBe(true)
    expect(notesMap.value.first).toMatchObject([firstNote])

    const secondNote = { ...secondSlot, content: 'Second note' }
    finishSecond({ note: secondNote })
    await second
    expect(notes.isSlotGenerating(secondSlot)).toBe(false)
    expect(notesMap.value.second).toMatchObject([secondNote])
  })

  it('ignores an out-of-order load and exposes the current chapter error', async () => {
    let finishFirst
    getTopicStudyNoteSlots
      .mockImplementationOnce(() => new Promise((resolve) => { finishFirst = resolve }))
      .mockResolvedValueOnce({ error: 'Cannot read notes' })
    const first = notes.loadTopicSlots(firstSlot.topic_id)

    selected.value = secondSlot.topic_id
    await notes.loadTopicSlots(secondSlot.topic_id)
    finishFirst({ slots: [{ ...firstSlot, content: 'Old result' }] })
    await first
    expect(notes.slotsError.value).toBe('Cannot read notes')
    expect(notes.sessionSlots.value).toEqual([])
  })

  it('continues polling a healthy generation past the former 15-poll limit', async () => {
    vi.useFakeTimers()
    getTopicStudyNoteSlots.mockResolvedValue({ slots: [{ ...firstSlot, is_generating: true }] })
    await notes.loadTopicSlots(firstSlot.topic_id)
    await vi.advanceTimersByTimeAsync(45000)
    expect(getTopicStudyNoteSlots.mock.calls.length).toBeGreaterThan(16)

    const completed = { ...firstSlot, content: 'Finished' }
    getTopicStudyNoteSlots.mockResolvedValueOnce({ slots: [completed] })
    await vi.advanceTimersByTimeAsync(2500)
    expect(notesMap.value.first).toEqual([completed])
    expect(notes.isSlotGenerating(notes.sessionSlots.value[0])).toBe(false)
    expect(vi.getTimerCount()).toBe(0)
  })
})

