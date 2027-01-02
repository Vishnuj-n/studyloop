import * as App from '../../bindings/ai-tutor/internal/app/app.js'

const DIAGNOSTIC_EXCLUDED_METHODS = new Set([
  'LogClientError',
  'LogFrontendEvent',
  'RecordClientDiagnostic',
  'GetDiagnosticsSummary',
  'ListDiagnostics',
  'TailLogFile',
  'BuildDiagnosticBundle',
  'ClearDiagnostics',
  'ResolveDiagnostic',
])

const rpcReportTimestamps = new Map()
const RPC_REPORT_COOLDOWN_MS = 10000

function reportRpcFailure(method, message, details = '') {
  try {
    if (!App || typeof App.RecordClientDiagnostic !== 'function') return
    const key = `${method}|${String(message).slice(0, 120)}`
    const now = Date.now()
    const prev = rpcReportTimestamps.get(key) || 0
    if (now - prev < RPC_REPORT_COOLDOWN_MS) return
    rpcReportTimestamps.set(key, now)
    if (rpcReportTimestamps.size > 200) {
      rpcReportTimestamps.clear()
    }
    const res = App.RecordClientDiagnostic('rpc_error', 'ERROR', `rpc:${method}`, String(message), details)
    if (res && typeof res.catch === 'function') {
      res.catch(() => {})
    }
  } catch {
    // Ignore when bridge unavailable or in unit tests
  }
}

function createInstrumentedBridge(source) {
  const bridge = {}
  if (!source) return bridge
  for (const prop of Object.keys(source)) {
    const val = source[prop]
    if (typeof val !== 'function' || DIAGNOSTIC_EXCLUDED_METHODS.has(prop)) {
      bridge[prop] = val
      continue
    }
    bridge[prop] = function (...args) {
      try {
        const result = val.apply(source, args)
        if (result && typeof result.then === 'function') {
          return result.then(
            (resolved) => {
              if (resolved && typeof resolved === 'object' && typeof resolved.error === 'string' && resolved.error.trim() !== '') {
                reportRpcFailure(prop, resolved.error)
              }
              return resolved
            },
            (err) => {
              reportRpcFailure(prop, err?.message || String(err), err?.stack || '')
              throw err
            }
          )
        }
        return result
      } catch (err) {
        reportRpcFailure(prop, err?.message || String(err), err?.stack || '')
        throw err
      }
    }
  }
  return bridge
}

const instrumentedBridge = createInstrumentedBridge(App)

// Centralized Wails bridge helpers make page-level code easier to debug.
function appBridge() {
  if (!App) {
    throw new Error('Wails backend bridge unavailable')
  }
  return instrumentedBridge
}

export function getReaderTopicBundle(topicID, notebookID = '') {
  return appBridge().GetReaderTopicBundle(topicID, notebookID)
}

export function getTopicCompressionStats(topicID, startPage = 0, endPage = 0) {
  return appBridge().GetTopicCompressionStats(topicID, startPage, endPage)
}

export function getAvailableTopics() {
  return appBridge().GetAvailableTopics()
}

export function askSocratic(notebookID, topicID, question, conversationHistory = []) {
  return appBridge().AskSocratic(notebookID, topicID, question, conversationHistory)
}

export function askReaderAI(
  topicID,
  notebookID,
  question,
  scope,
  currentPage,
  chapterStartPage,
  chapterEndPage
) {
  return appBridge().AskReaderAI(
    topicID,
    notebookID || '',
    question,
    scope,
    currentPage || 0,
    chapterStartPage || 0,
    chapterEndPage || 0
  )
}

export function activateTask(taskID) {
  return appBridge().ActivateTask(taskID)
}

export function initializeReadingSession(taskID, notebookID, topicID, startPage, endPage) {
  return appBridge().InitializeReadingSession(
    taskID,
    notebookID || '',
    topicID || '',
    startPage || 0,
    endPage || 0
  )
}

export function getReadingTaskHistory(notebookID = '', limit = 50, offset = 0) {
  return appBridge().GetReadingTaskHistory(notebookID || '', limit, offset)
}

export function revertReadingTaskSession(taskID) {
  return appBridge().RevertReadingTaskSession(taskID)
}

export function returnToReading(quizTaskID) {
  return appBridge().ReturnToReading(quizTaskID)
}



export async function completeReading(taskID, splitPage = 0) {
  const pageNum = Number.parseInt(splitPage) || 0
  console.warn('[COMPLETE_SESSION] appApi.completeReading request', { taskID, splitPage: pageNum })
  try {
    const response = await appBridge().CompleteReading(taskID, pageNum)
    console.warn('[COMPLETE_SESSION] appApi.completeReading raw backend response', response)
    return response
  } catch (err) {
    console.error('[COMPLETE_SESSION] appApi.completeReading thrown error', err)
    throw err
  }
}

export function skipReadingTask(taskID) {
  return appBridge().SkipReadingTask(taskID)
}

export function getTask(taskID) {
  return appBridge().GetTask(taskID)
}

export function getTaskContext(taskID) {
  return appBridge().GetTaskContext(taskID)
}


export function generateQuizForPageRange(notebookID, startPage, endPage) {
  return appBridge().GenerateQuizForPageRange(notebookID, startPage, endPage)
}

export function submitQuizAttempt(taskID, answers, reflectionText = '') {
  return appBridge().SubmitQuizAttemptWithReflection(taskID, answers, reflectionText)
}


export function generateFlashcards(taskID) {
  return appBridge().GenerateFlashcards(taskID)
}

export function retryFlashcardGeneration(taskID) {
  return appBridge().RetryFlashcardGeneration(taskID)
}

export async function analyzeQuizFailure(
  notebookID,
  topicID,
  startPage,
  endPage,
  failedQuestionsJSON,
  includeBookText = false
) {
  return appBridge().AnalyzeQuizFailure(
    notebookID || '',
    topicID || '',
    startPage || 0,
    endPage || 0,
    failedQuestionsJSON || '[]',
    !!includeBookText
  )
}

export function getTodayPlan(timezoneOffsetMinutes) {
  if (typeof timezoneOffsetMinutes === 'number') {
    return appBridge().GetTodayPlan(timezoneOffsetMinutes)
  }
  return appBridge().GetTodayPlan()
}

export function getDashboardOverview(timezoneOffsetMinutes) {
  return appBridge().GetDashboardOverview(timezoneOffsetMinutes)
}

// Comprehensive Mode endpoints (Phase 1)
export function generateManualFlashcards(notebookID, startPage, endPage) {
  return appBridge().GenerateManualFlashcards(notebookID, startPage, endPage)
}

export function generateComprehensiveExam(notebookID, startPage, endPage, quizTaskID = '') {
  return appBridge().GenerateVivaExam(notebookID, startPage, endPage, quizTaskID)
}

export function scoreShortAnswer(questionID, userAnswer) {
  return appBridge().ScoreShortAnswer(questionID, userAnswer)
}

export function createInstantExamQuestion(notebookID, startPage, endPage, prompt) {
  return appBridge().CreateInstantExamQuestion(notebookID, startPage, endPage, prompt)
}

export function scoreShortAnswerFollowUp(questionID, initialAnswer, followUpAnswer, priorProbe = '') {
  return appBridge().ScoreShortAnswerFollowUp(questionID, initialAnswer, followUpAnswer, priorProbe)
}

export function completeExaminerTask(taskID, questionID) {
  return appBridge().CompleteExaminerTask(taskID, questionID)
}

export function getReviewSession(taskID, notebookID = '') {
  return appBridge().GetReviewSession(taskID, notebookID)
}

export function recordCardReview(taskID, cardID, rating) {
  return appBridge().RecordCardReview(taskID, cardID, rating)
}

export function completeReviewSession(taskID) {
  return appBridge().CompleteReviewSession(taskID)
}

export function suspendFlashcard(taskID, cardID) {
  return appBridge().SuspendFlashcard(taskID, cardID)
}

export function getFlashcardsDeckOverview() {
  return appBridge().GetFlashcardsDeckOverview()
}

export function toggleCardSuspension(cardID, suspended) {
  return appBridge().ToggleCardSuspension(cardID, suspended)
}

export function toggleNotebookCards(notebookID, suspended) {
  return appBridge().ToggleNotebookCards(notebookID, suspended)
}

export function updateFlashcardContent(cardID, prompt, answer) {
  return appBridge().UpdateFlashcardContent(cardID, prompt, answer)
}

export function deleteFlashcard(cardID) {
  return appBridge().DeleteFlashcard(cardID)
}

export function getNotebooks(topicID = '', profileID = '') {
  return appBridge().GetNotebooks(topicID, profileID)
}

export function getNotebookTopicTree() {
  return appBridge().GetNotebookTopicTree()
}

export function uploadYouTubeNotebook(videoURL) {
  return appBridge().UploadYouTubeNotebook(videoURL)
}

export async function selectAnkiFile() {
  return await appBridge().SelectAnkiFile()
}

export async function importAnkiDeck(filePath, targetNotebookID = '', targetTopicID = '', preserveHistory = true) {
  return await appBridge().ImportAnkiDeck(filePath, targetNotebookID, targetTopicID, preserveHistory)
}

export async function uploadStructuredPDF() {
  return await appBridge().UploadStructuredPDF()
}

export async function upgradeNotebookToStructuredPDF(notebookID) {
  return await appBridge().UpgradeNotebookToStructuredPDF(notebookID)
}

export function uploadNotebook(fileBytes, fileName) {
  return appBridge().UploadNotebook(fileBytes, fileName)
}

export function uploadNotebookFromPicker() {
  return appBridge().UploadNotebookFromPicker()
}

export function draftNotebookSyllabus(notebookID, regenerate = false) {
  return appBridge().DraftNotebookSyllabus(notebookID, regenerate)
}

export function cleanSyllabus(notebookID) {
  return appBridge().CleanSyllabus(notebookID)
}

export function confirmNotebookSyllabus(notebookID, chapters) {
  return appBridge().ConfirmNotebookSyllabus(notebookID, chapters)
}

export function updateNotebookTitle(notebookID, title) {
  return appBridge().UpdateNotebookTitle(notebookID, title)
}

export function updateNotebookPriority(notebookID, priority) {
  return appBridge().UpdateNotebookPriority(notebookID, priority)
}

export function deleteNotebook(notebookID) {
  return appBridge().DeleteNotebook(notebookID)
}

export function getUserSettings() {
  return appBridge().GetUserSettings()
}

export function updateUserSettings(settings) {
  return appBridge().UpdateUserSettings(settings)
}

export function getStudyNotesSettings() {
  return appBridge().GetStudyNotesSettings()
}

export function setStudyNotesSettings(autoGenerate, detailLevel = 'briefing', showRecap = true) {
  return appBridge().SetStudyNotesSettings(Boolean(autoGenerate), detailLevel || 'briefing', Boolean(showRecap))
}

export function trackAnalyticsEvent(eventType, fileHash, pageNumber, metadata) {
  const metaStr = typeof metadata === 'object' ? JSON.stringify(metadata) : metadata || ''
  return appBridge().TrackAnalyticsEvent(eventType, fileHash || '', pageNumber || 0, metaStr)
}

export function getLLMSettings() {
  return appBridge().GetLLMSettings()
}

export function getLLMProviderPreset(provider) {
  return appBridge().GetLLMProviderPreset(provider)
}

export function updateLLMSettings(settings) {
  return appBridge().UpdateLLMSettings(settings)
}

export function saveLLMAPIKey(tier, key) {
  return appBridge().SaveLLMAPIKey(tier, key)
}

export function deleteLLMAPIKey(tier) {
  return appBridge().DeleteLLMAPIKey(tier)
}

export function testLLMConnection(tier, provider, baseURL, model, apiKey) {
  return appBridge().TestLLMConnection(tier || 'fast', provider || '', baseURL || '', model || '', apiKey || '')
}

export function testLLMLimits(tier, provider, baseURL, model, apiKey, maxInput) {
  return appBridge().TestLLMLimits(
    tier || 'fast',
    provider || '',
    baseURL || '',
    model || '',
    apiKey || '',
    Number(maxInput) || 0
  )
}

export function initializeRAG() {
  return appBridge().InitializeRAG()
}

export function getProfiles() {
  return appBridge().GetProfiles()
}

export function createProfile(name, deadlineStr) {
  return appBridge().CreateProfile(name, deadlineStr)
}

export function updateProfile(id, name, deadlineStr) {
  return appBridge().UpdateProfile(id, name, deadlineStr)
}

export function updateProfileWithInheritance(id, name, deadlineStr, inheritedIDs) {
  const bridge = appBridge()
  console.log('[appApi] updateProfileWithInheritance invoking bridge:', {
    hasMethod: typeof bridge.UpdateProfileWithInheritance === 'function',
    availableMethods: Object.keys(bridge).filter((k) => k.toLowerCase().includes('profile')),
    args: { id, name, deadlineStr, inheritedIDs: inheritedIDs || [] },
  })
  if (typeof bridge.UpdateProfileWithInheritance !== 'function') {
    console.error('[appApi] bridge.UpdateProfileWithInheritance is NOT A FUNCTION on App bindings!')
    throw new Error('UpdateProfileWithInheritance backend method not found on bridge')
  }
  return bridge.UpdateProfileWithInheritance(id, name, deadlineStr, inheritedIDs || [])
}

export function updateFlashcardSharing(profileID, inheritedIDs) {
  return appBridge().UpdateFlashcardSharing(profileID, inheritedIDs || [])
}

export function getDueCardStats() {
  return appBridge().GetDueCardStats()
}

export function deleteProfile(id) {
  return appBridge().DeleteProfile(id)
}

export function setActiveProfileID(profileID) {
  return appBridge().SetActiveProfileID(profileID || '')
}

export function assignNotebookToProfile(notebookID, profileID) {
  return appBridge().AssignNotebookToProfile(notebookID, profileID)
}

export function updateNotebookStudyStatus(notebookID, studyStatus) {
  return appBridge().UpdateNotebookStudyStatus(notebookID, studyStatus)
}

export function isOnboarded() {
  return appBridge().IsOnboarded()
}

export function triggerCloudSync() {
  return appBridge().TriggerCloudSync()
}

export function getProfileDailyPace(profileID) {
  return appBridge().GetProfileDailyPace(profileID)
}

export function completeRescue(taskID) {
  return appBridge().CompleteRescue(taskID)
}

export function completeMilestoneExam(taskID, score) {
  return appBridge().CompleteMilestoneExam(taskID, score)
}

export function getFlashcardDueTimeline(timezoneOffsetMinutes) {
  return appBridge().GetFlashcardDueTimeline(timezoneOffsetMinutes)
}

export function getAppEnv() {
  return appBridge().GetAppEnv()
}

export function loginStudent(username, password) {
  return appBridge().LoginStudent(username, password)
}

export function signUpStudent(username, password, classroomCode) {
  return appBridge().SignUpStudent(username, password, classroomCode)
}

export function logoutStudent() {
  return appBridge().LogoutStudent()
}

export function getCloudConfig() {
  return appBridge().GetCloudConfig()
}

export function getTopicSectionsContent(topicID, notebookID) {
  return appBridge().GetTopicSectionsContent(topicID, notebookID)
}

export function checkForUpdates() {
  return appBridge().CheckForUpdates()
}

export function getReleaseNotes() {
  return appBridge().GetReleaseNotes()
}

export function openRepoURL() {
  return appBridge().OpenRepoURL()
}

export function downloadAndApplyUpdate() {
  return appBridge().DownloadAndApplyUpdate()
}

export function startTopicAudioOverview(topicID, notebookID = '', startPage = 0, endPage = 0, voice = 'en-US-ChristopherNeural') {
  return appBridge().StartTopicAudioOverview(topicID, notebookID, startPage, endPage, voice)
}

export function stopTopicAudioOverview() {
  return appBridge().StopTopicAudioOverview()
}

export function logFrontendEvent(level, component, event, details = '') {
  try {
    const bridge = window?.go?.main?.App
    if (bridge && bridge.LogFrontendEvent) {
      const detailsStr = typeof details === 'string' ? details : JSON.stringify(details)
      bridge.LogFrontendEvent(level, component, event, detailsStr)
    }
  } catch (err) {
    console.error('Failed to forward log to backend:', err)
  }
}

export function listExtensions() {
  return appBridge().ListExtensions()
}

export function setupExtension(id) {
  return appBridge().SetupExtension(id)
}

export function cancelExtensionSetup() {
  return appBridge().CancelExtensionSetup()
}

export function runExtension(id, input = '') {
  return appBridge().RunExtension(id, input)
}

export function simplifyReadingContent(content, level = '') {
  return appBridge().SimplifyReadingContent(content, level)
}

export function startBrowserAuth(mode = 'sign-in') {
  return appBridge().StartBrowserAuth(mode)
}

export function openURLInBrowser(url) {
  return appBridge().OpenURLInBrowser(url)
}

export function getExtensionConfig() {
  return appBridge().GetExtensionConfig()
}

export function saveExtensionConfig(configJSON) {
  return appBridge().SaveExtensionConfig(configJSON)
}

export function getGamificationState() {
  return appBridge().GetGamificationState()
}

export function getGamificationStore() {
  return appBridge().GetGamificationStore()
}

export function unlockCosmeticItem(itemID, price) {
  return appBridge().UnlockCosmeticItem(itemID, price)
}

export function claimLootBox(boxID) {
  return appBridge().ClaimLootBox(boxID)
}

export function claimAchievement(achievementID) {
  return appBridge().ClaimAchievement(achievementID)
}

export function buyStreakFreeze() {
  return appBridge().BuyStreakFreeze()
}

export function restoreSession(userID, email, isPro, verifiedAt) {
  return appBridge().RestoreSession(userID || '', email || '', !!isPro, verifiedAt || 0)
}

export function getUserSession() {
  return appBridge().GetUserSession()
}

export function clearSession() {
  return appBridge().ClearSession()
}

export function setLLMPromptLogging(enabled) {
  try {
    return appBridge().SetLLMPromptLogging(Boolean(enabled))
  } catch (err) {
    console.warn('[DEV] SetLLMPromptLogging bridge error:', err)
    return false
  }
}

export function getLLMPromptLogging() {
  try {
    return appBridge().GetLLMPromptLogging()
  } catch (err) {
    console.warn('[DEV] GetLLMPromptLogging bridge error:', err)
    return false
  }
}

export async function setLogLevel(level) {
  try {
    const bridge = appBridge()
    if (bridge.SetLogLevel) {
      return await bridge.SetLogLevel(level)
    }
    return { error: 'SetLogLevel implementation unavailable' }
  } catch (err) {
    console.warn('[DEV] SetLogLevel bridge error:', err)
    return { error: err.message }
  }
}

export async function getLogLevel() {
  try {
    const bridge = appBridge()
    if (bridge.GetLogLevel) {
      return await bridge.GetLogLevel()
    }
    if (bridge.GetUserSettings) {
      const settings = await bridge.GetUserSettings()
      return settings?.log_level || 'INFO'
    }
    return 'INFO'
  } catch (err) {
    console.warn('[DEV] GetLogLevel bridge error:', err)
    return 'INFO'
  }
}

export function openDataDirectory(subDir = '') {
  try {
    return appBridge().OpenDataDirectory(subDir)
  } catch (err) {
    console.warn('[DEV] OpenDataDirectory bridge error:', err)
    return { error: err.message }
  }
}

export function getNotebookCertificateStats(notebookID) {
  try {
    return appBridge().GetNotebookCertificateStats(notebookID)
  } catch (err) {
    console.error('Failed fetching notebook certificate stats:', err)
    throw err
  }
}

export function generateStudyNote(topicID, notebookID = '') {
  try {
    return appBridge().GenerateStudyNote(topicID, notebookID)
  } catch (err) {
    console.error('Failed generating topic study note:', err)
    throw err
  }
}

export function generateStudyNoteForRange(topicID, notebookID = '', startPage = 0, endPage = 0) {
  try {
    return appBridge().GenerateStudyNoteForRange(topicID, notebookID, startPage, endPage)
  } catch (err) {
    console.error('Failed generating topic study note for range:', err)
    throw err
  }
}

export function getStudyNote(topicID) {
  try {
    return appBridge().GetStudyNote(topicID)
  } catch (err) {
    console.error('Failed fetching topic study note:', err)
    throw err
  }
}

export function getStudyNoteForRange(topicID, startPage = 0, endPage = 0) {
  try {
    return appBridge().GetStudyNoteForRange(topicID, Number(startPage) || 0, Number(endPage) || 0)
  } catch (err) {
    console.error('Failed fetching topic study note for range:', err)
    throw err
  }
}

export function getTopicStudyNoteSlots(topicID) {
  try {
    return appBridge().GetTopicStudyNoteSlots(topicID)
  } catch (err) {
    console.error('Failed fetching topic study note slots:', err)
    throw err
  }
}

export async function isTopicNoteGenerating(topicID, notebookID = '', startPage = 0, endPage = 0) {
  try {
    return await appBridge().IsTopicNoteGenerating(topicID, notebookID, Number(startPage) || 0, Number(endPage) || 0)
  } catch (err) {
    console.error('Failed checking if topic note is generating:', err)
    return false
  }
}

export function updateStudyNote(topicID, startPage = 0, endPage = 0, content = '') {
  try {
    // If called with (topicID, content) backward-compatibility
    if (typeof startPage === 'string' && content === '') {
      content = startPage
      startPage = 0
      endPage = 0
    }
    return appBridge().UpdateStudyNote(topicID, Number(startPage) || 0, Number(endPage) || 0, content)
  } catch (err) {
    console.error('Failed updating topic study note:', err)
    throw err
  }
}

export function createStudyNote(topicID, startPage, endPage, content) {
  return appBridge().CreateStudyNote(topicID, startPage, endPage, content)
}

export function reorderTopicStudyNotes(topicID, slots = []) {
  try {
    const payload = slots.map((s) => ({
      start_page: Number(s.start_page) || 0,
      end_page: Number(s.end_page) || 0,
    }))
    return appBridge().ReorderTopicStudyNotes(topicID, payload)
  } catch (err) {
    console.error('Failed reordering topic study notes:', err)
    throw err
  }
}

export function getNotesByNotebook(notebookID = '') {
  try {
    return appBridge().GetNotesByNotebook(notebookID)
  } catch (err) {
    console.error('Failed fetching notes by notebook:', err)
    throw err
  }
}

export function markTopicReviewed(topicID, startPage = 0, endPage = 0) {
  try {
    return appBridge().MarkTopicReviewed(topicID, Number(startPage) || 0, Number(endPage) || 0)
  } catch (err) {
    console.error('Failed marking topic reviewed:', err)
    throw err
  }
}

export function unmarkTopicReviewed(topicID, startPage = 0, endPage = 0) {
  try {
    return appBridge().UnmarkTopicReviewed(topicID, Number(startPage) || 0, Number(endPage) || 0)
  } catch (err) {
    console.error('Failed unmarking topic reviewed:', err)
    throw err
  }
}

export function openNotesFolder(notebookID = '', topicID = '') {
  try {
    return appBridge().OpenNotesFolder(notebookID || '', topicID || '')
  } catch (err) {
    console.error('Failed opening notes folder:', err)
    throw err
  }
}

export function saveNoteImage(topicID = '', notebookID = '', fileName = 'pasted_image.png', fileBytes = []) {
  try {
    return appBridge().SaveNoteImage(topicID || '', notebookID || '', fileName || 'pasted_image.png', fileBytes)
  } catch (err) {
    console.error('Failed saving note image:', err)
    throw err
  }
}








export function getPreferredLanguage() {
  return appBridge().GetPreferredLanguage()
}

export function setPreferredLanguage(lang) {
  return appBridge().SetPreferredLanguage(lang)
}

export function getPromptStudioTemplates() {
  return appBridge().GetPromptStudioTemplates()
}

export function getPromptVariants(category) {
  return appBridge().GetPromptVariants(category)
}

export function savePromptVariant(variant) {
  return appBridge().SavePromptVariant(variant)
}

export function setActivePromptVariant(category, variantID) {
  return appBridge().SetActivePromptVariant(category, variantID)
}

export function deletePromptVariant(variantID) {
  return appBridge().DeletePromptVariant(variantID)
}

export function setPromptNotebookAssignment(notebookID, category, variantID) {
  return appBridge().SetPromptNotebookAssignment(notebookID, category, variantID)
}

export function sendNativeNotification(title, body = '') {
  return appBridge().SendNativeNotification(title, body)
}

function callObsMethod(methodName, ...args) {
  const fn = App?.[methodName]
  if (typeof fn !== 'function') {
    return Promise.resolve({
      error: `Backend method ${methodName} is unavailable. Restart wails3 dev to load regenerated bindings.`,
    })
  }
  return fn(...args)
}

export function getDiagnosticsSummary() {
  return callObsMethod('GetDiagnosticsSummary')
}

export function listDiagnostics(kind = 'issues', includeResolved = false, limit = 200) {
  return callObsMethod('ListDiagnostics', kind, includeResolved, limit)
}

export function resolveDiagnostic(fingerprint, resolved = true) {
  return callObsMethod('ResolveDiagnostic', fingerprint, resolved)
}

export function clearDiagnostics(mode = 'all') {
  return callObsMethod('ClearDiagnostics', mode)
}

export function recordClientDiagnostic(kind, level, component, message, details = '') {
  const fn = App?.RecordClientDiagnostic
  if (typeof fn !== 'function') return Promise.resolve()
  return fn(kind, level, component, message, details)
}

export function tailLogFile(fileName = 'app.log', maxLines = 200, levelFilter = 'ALL', search = '') {
  return callObsMethod('TailLogFile', fileName, maxLines, levelFilter, search)
}

export function runFlowHealthChecks() {
  return callObsMethod('RunFlowHealthChecks')
}

export function buildDiagnosticBundle() {
  return callObsMethod('BuildDiagnosticBundle')
}
