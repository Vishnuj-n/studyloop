import { onScopeDispose, ref } from 'vue'
import { createStudyNote, generateStudyNoteForRange, getTopicStudyNoteSlots, updateStudyNote } from '../services/appApi'

const NOTES_POLL_INTERVAL_MS = 2500
const MAX_CONSECUTIVE_POLL_FAILURES = 15

export function getSlotKey(slot) {
  return JSON.stringify([slot.topic_id, slot.start_page, slot.end_page])
}

export function useStudyNotes(selectedTopicID, notesMap) {
  const sessionSlots = ref([])
  const loadingSlots = ref(false)
  const slotsError = ref('')
  const generatingSlots = ref(new Set())
  const creatingSlots = new Set()
  let requestID = 0
  let failures = 0
  let pollTimer

  onScopeDispose(() => {
    clearTimeout(pollTimer)
    requestID++
  })

  function isSlotGenerating(slot) {
    return generatingSlots.value.has(getSlotKey(slot)) || Boolean(slot.is_generating)
  }

  function updateNote(note) {
    const key = getSlotKey(note)
    const notes = notesMap.value[note.topic_id] || []
    notesMap.value[note.topic_id] = [...notes.filter((existing) => getSlotKey(existing) !== key), note]
    if (selectedTopicID.value === note.topic_id) {
      const current = sessionSlots.value.find((slot) => getSlotKey(slot) === key)
      if (current) Object.assign(current, note)
    }
  }

  async function loadTopicSlots(topicID, background = false) {
    if (!topicID || selectedTopicID.value !== topicID) return
    const id = ++requestID
    clearTimeout(pollTimer)
    if (!background) {
      failures = 0
      loadingSlots.value = true
    }

    const isCurrent = () => id === requestID && selectedTopicID.value === topicID
    const schedulePoll = () => {
      pollTimer = setTimeout(() => loadTopicSlots(topicID, true), NOTES_POLL_INTERVAL_MS)
    }

    try {
      const result = await getTopicStudyNoteSlots(topicID)
      if (!isCurrent()) return
      if (result?.error || !Array.isArray(result?.slots)) {
        throw new Error(result?.error || 'Unable to load study notes.')
      }

      failures = 0
      slotsError.value = ''
      sessionSlots.value = result.slots
      notesMap.value[topicID] = result.slots.filter((slot) => slot.content?.trim())
      if (result.slots.some((slot) => slot.is_generating)) schedulePoll()
    } catch (error) {
      if (!isCurrent()) return
      if (background && ++failures < MAX_CONSECUTIVE_POLL_FAILURES) {
        schedulePoll()
      } else {
        slotsError.value = error.message || 'Unable to load study notes.'
      }
    } finally {
      if (isCurrent()) loadingSlots.value = false
    }
  }

  async function saveNote(slot, content, create = false) {
    const save = create ? createStudyNote : updateStudyNote
    const key = getSlotKey(slot)
    if (create) creatingSlots.add(key)
    try {
      const result = await save(slot.topic_id, slot.start_page, slot.end_page, content)
      if (result?.error || !result?.success) {
        throw new Error(result?.error || 'Failed to save note.')
      }
      updateNote({ ...slot, content, ...result.note })
    } finally {
      if (create) creatingSlots.delete(key)
    }
  }

  async function generateNote(slot, notebookID, saveDraft) {
    const key = getSlotKey(slot)
    if (isSlotGenerating(slot)) return
    if (creatingSlots.has(key)) throw new Error('This note is being saved. Try again when the save finishes.')
    generatingSlots.value.add(key)
    try {
      if (saveDraft) await saveDraft()
      const result = await generateStudyNoteForRange(slot.topic_id, notebookID, slot.start_page, slot.end_page)
      if (result?.error || !result?.note) {
        throw new Error(result?.error || 'Failed to generate note.')
      }
      updateNote({ ...slot, ...result.note, is_generating: false })
      return result.note
    } finally {
      generatingSlots.value.delete(key)
    }
  }

  return { sessionSlots, loadingSlots, slotsError, isSlotGenerating, loadTopicSlots, saveNote, generateNote, updateNote }
}
