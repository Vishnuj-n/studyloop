package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"ai-tutor/internal/models"
	"ai-tutor/internal/utils"


	"github.com/google/uuid"
)

// GetActiveProfileID retrieves the active profile ID from settings.
func (r *Repository) GetActiveProfileID() (string, error) {
	var activeProfileID sql.NullString
	err := r.db.QueryRow(`SELECT COALESCE(active_profile_id, '') FROM user_settings WHERE id = 1`).Scan(&activeProfileID)
	if err != nil {
		return "", err
	}
	return activeProfileID.String, nil
}

// SetActiveProfileID updates the active profile ID in user_settings.
// ponytail: dedicated single-column mutation prevents clobbering active profile settings with stale state.
func (r *Repository) SetActiveProfileID(profileID string) error {
	var val interface{} = nil
	if profileID != "" {
		val = profileID
	}
	_, err := r.db.Exec(`UPDATE user_settings SET active_profile_id = ?, updated_at = CURRENT_TIMESTAMP WHERE id = 1`, val)
	return err
}

// GetDefaultProfileID retrieves the oldest profile ID.
func (r *Repository) GetDefaultProfileID() (string, error) {
	var id string
	err := r.db.QueryRow(`
		SELECT id FROM study_profiles ORDER BY created_at ASC LIMIT 1
	`).Scan(&id)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return id, err
}

// GetRAGEnabled returns the status of RAG flag.
func (r *Repository) GetRAGEnabled() (bool, error) {
	var enabled bool
	err := r.db.QueryRow(`
		SELECT COALESCE(rag_enabled, 0)
		FROM user_settings
		WHERE id = 1
	`).Scan(&enabled)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return enabled, err
}

// GetUserSettings returns the full settings config.
func (r *Repository) GetUserSettings() (*models.UserSettings, error) {
	var s models.UserSettings
	var activeProfileID sql.NullString
	err := r.db.QueryRow(`
		SELECT max_flashcards_per_session, COALESCE(study_start_time, '17:00'), COALESCE(study_end_time, '18:00'), COALESCE(study_slots_json, '[]'), COALESCE(reminders_enabled, 1), COALESCE(show_reward_notifications, 1), COALESCE(ask_profile_on_startup, 1), COALESCE(active_profile_id, ''), COALESCE(cloud_sync_url, ''), COALESCE(cloud_api_token, ''), COALESCE(theme, 'dark-gruvbox'), COALESCE(rag_enabled, 0), COALESCE(rag_notebook_chapter, 1), COALESCE(rag_entire_notebook, 1), COALESCE(rag_queue_study, 1), COALESCE(default_remedial_strategy, 'FAST'), COALESCE(classroom_code, ''), COALESCE(student_username, ''), COALESCE(last_synced_at, 0), COALESCE(analytics_enabled, 0), COALESCE(anonymous_user_id, ''), COALESCE(target_session_words, 3000), COALESCE(min_session_words, 0), COALESCE(max_active_notebooks, 4), COALESCE(quiz_question_count, 8), COALESCE(quiz_passing_score, 70), COALESCE(tutor_style, 'socratic'), COALESCE(llm_prompt_logging, 0), COALESCE(log_level, 'INFO'), COALESCE(prompt_compression_mode, 'OVER_LIMIT'), COALESCE(prompt_compression_rate, 0.80), COALESCE(preferred_language, 'english'), COALESCE(auto_generate_study_notes, 0), COALESCE(notes_detail_level, 'briefing'), COALESCE(notes_model_tier, 'fast'), COALESCE(show_recap_before_reading, 1), COALESCE(quiz_synthesis_mode, 'quiz_only'), COALESCE(rate_limit_strategy, 'STANDARD')
		FROM user_settings
		WHERE id = 1
	`).Scan(&s.MaxFlashcardsPerSession, &s.StudyStartTime, &s.StudyEndTime, &s.StudySlotsJSON, &s.RemindersEnabled, &s.ShowRewardNotifications, &s.AskProfileOnStartup, &activeProfileID, &s.CloudSyncURL, &s.CloudAPIToken, &s.Theme, &s.RAGEnabled, &s.RAGNotebookChapter, &s.RAGEntireNotebook, &s.RAGQueueStudy, &s.DefaultRemedialStrategy, &s.ClassroomCode, &s.StudentUsername, &s.LastSyncedAt, &s.AnalyticsEnabled, &s.AnonymousUserID, &s.TargetSessionWords, &s.MinSessionWords, &s.MaxActiveNotebooks, &s.QuizQuestionCount, &s.QuizPassingScore, &s.TutorStyle, &s.LLMPromptLogging, &s.LogLevel, &s.PromptCompressionMode, &s.PromptCompressionRate, &s.PreferredLanguage, &s.AutoGenerateStudyNotes, &s.NotesDetailLevel, &s.NotesModelTier, &s.ShowRecapBeforeReading, &s.QuizSynthesisMode, &s.RateLimitStrategy)
	if err == sql.ErrNoRows {
		s = models.UserSettings{
			MaxFlashcardsPerSession: 30,
			StudyStartTime:          "17:00",
			StudyEndTime:            "18:00",
			StudySlotsJSON:          "[]",
			RemindersEnabled:        true,
			ShowRewardNotifications: true,
			AskProfileOnStartup:     true,
			Theme:                   "dark-gruvbox",
			RAGEnabled:              false,
			RAGNotebookChapter:      true,
			RAGEntireNotebook:       true,
			RAGQueueStudy:           true,
			DefaultRemedialStrategy: "FAST",
			AnalyticsEnabled:        false,
			AnonymousUserID:         "",
			TargetSessionWords:      3000,
			MinSessionWords:         0,
			MaxActiveNotebooks:      4,
			QuizQuestionCount:       8,
			QuizPassingScore:        70,
			TutorStyle:              "socratic",
			LogLevel:                "INFO",
			PromptCompressionMode:   "OVER_LIMIT",
			PromptCompressionRate:   0.80,
			PreferredLanguage:       "english",
			AutoGenerateStudyNotes:  false,
			NotesDetailLevel:        "briefing",
			NotesModelTier:          "fast",
			ShowRecapBeforeReading:  true,
			QuizSynthesisMode:       "quiz_only",
			RateLimitStrategy:       models.RateLimitStrategyStandard,
		}
	} else if err != nil {
		return nil, err
	} else {
		if activeProfileID.Valid {
			s.ActiveProfileID = activeProfileID.String
		}
	}
	s.PreferredLanguage = strings.ToLower(strings.TrimSpace(s.PreferredLanguage))
	if s.PreferredLanguage == "" {
		s.PreferredLanguage = "english"
	}
	if s.NotesDetailLevel == "" {
		s.NotesDetailLevel = "briefing"
	}
	if s.NotesModelTier == "" {
		s.NotesModelTier = "fast"
	}
	s.QuizSynthesisMode = NormalizeQuizSynthesisMode(s.QuizSynthesisMode)
	if s.StudySlotsJSON == "" {
		s.StudySlotsJSON = "[]"
	}
	if s.TargetSessionWords <= 0 {
		s.TargetSessionWords = 3000
		if _, updateErr := r.db.Exec(`UPDATE user_settings SET target_session_words = ? WHERE id = 1`, s.TargetSessionWords); updateErr != nil {
			utils.Warnf("failed to persist default target_session_words: %v", updateErr)
		}
	}
	if s.MaxActiveNotebooks < 0 {
		s.MaxActiveNotebooks = 4
	}
	if s.QuizQuestionCount <= 0 {
		quizCount := 8
		s.QuizQuestionCount = quizCount
	}
	if s.QuizPassingScore <= 0 {
		s.QuizPassingScore = 70
	}
	if s.TutorStyle == "" {
		s.TutorStyle = "socratic"
	}

	// Auto-generate anonymous_user_id if not set yet
	if s.AnonymousUserID == "" {
		newUUID := uuid.New().String()
		_, updateErr := r.db.Exec(`UPDATE user_settings SET anonymous_user_id = ? WHERE id = 1`, newUUID)
		if updateErr != nil {
			utils.Warnf("failed to generate and save anonymous_user_id: %v", updateErr)
		} else {
			s.AnonymousUserID = newUUID
		}
	}

	// Verify if active profile exists
	if s.ActiveProfileID != "" {
		var exists bool
		if err := r.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM study_profiles WHERE id = ?)`, s.ActiveProfileID).Scan(&exists); err != nil {
			return nil, fmt.Errorf("failed to check active profile existence: %w", err)
		}
		if !exists {
			s.ActiveProfileID = ""
		}
	}

	// Read active profile's settings & cloud credentials if available
	if s.ActiveProfileID != "" {
		var profClassroom, profUser, profToken, profTheme, profStrategy, profTutorStyle sql.NullString
		var profTargetWords, profMinWords, profMaxFlashcards, profMaxActive sql.NullInt64
		var profQuizCount, profQuizScore sql.NullInt64

		err := r.db.QueryRow(`
			SELECT COALESCE(classroom_code, ''), COALESCE(student_username, ''), COALESCE(cloud_api_token, ''),
			       theme, default_remedial_strategy, tutor_style,
			       target_session_words, min_session_words, max_flashcards_per_session, max_active_notebooks,
			       quiz_question_count, quiz_passing_score
			FROM study_profiles
			WHERE id = ?
		`, s.ActiveProfileID).Scan(
			&profClassroom, &profUser, &profToken,
			&profTheme, &profStrategy, &profTutorStyle,
			&profTargetWords, &profMinWords, &profMaxFlashcards, &profMaxActive,
			&profQuizCount, &profQuizScore,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to query active profile credentials and settings: %w", err)
		}
		s.ClassroomCode = profClassroom.String
		s.StudentUsername = profUser.String
		s.CloudAPIToken = profToken.String
		if profTheme.Valid && strings.TrimSpace(profTheme.String) != "" {
			s.Theme = profTheme.String
		}
		if profStrategy.Valid && strings.TrimSpace(profStrategy.String) != "" {
			s.DefaultRemedialStrategy = profStrategy.String
		}
		if profTutorStyle.Valid && strings.TrimSpace(profTutorStyle.String) != "" {
			s.TutorStyle = profTutorStyle.String
		}
		if profTargetWords.Valid && profTargetWords.Int64 > 0 {
			s.TargetSessionWords = int(profTargetWords.Int64)
		}
		if profMinWords.Valid && profMinWords.Int64 >= 0 {
			s.MinSessionWords = int(profMinWords.Int64)
		}
		if profMaxFlashcards.Valid && profMaxFlashcards.Int64 > 0 {
			s.MaxFlashcardsPerSession = int(profMaxFlashcards.Int64)
		}
		if profMaxActive.Valid && profMaxActive.Int64 >= 0 {
			s.MaxActiveNotebooks = int(profMaxActive.Int64)
		}
		if profQuizCount.Valid && profQuizCount.Int64 > 0 {
			s.QuizQuestionCount = int(profQuizCount.Int64)
		}
		if profQuizScore.Valid && profQuizScore.Int64 > 0 {
			s.QuizPassingScore = int(profQuizScore.Int64)
		}
	}

	return &s, nil
}

// UpdateUserSettings updates the user settings.
func (r *Repository) UpdateUserSettings(s models.UserSettings) error {
	var activeProfileID interface{} = nil
	if s.ActiveProfileID != "" {
		activeProfileID = s.ActiveProfileID
	}
	theme := s.Theme
	if theme == "" {
		theme = "dark-gruvbox"
	}
	strategy := s.DefaultRemedialStrategy
	if strategy == "" {
		strategy = "FAST"
	}
	targetWords := s.TargetSessionWords
	if targetWords <= 0 {
		targetWords = 3000
	}
	minWords := s.MinSessionWords
	if minWords < 0 {
		minWords = 0
	}
	maxActive := s.MaxActiveNotebooks
	if maxActive < 0 {
		maxActive = 4
	}
	quizCount := s.QuizQuestionCount
	if quizCount <= 0 {
		quizCount = 8
	}
	passingScore := s.QuizPassingScore
	if passingScore <= 0 {
		passingScore = 70
	}
	tutorStyle := s.TutorStyle
	if tutorStyle == "" {
		tutorStyle = "socratic"
	}
	studySlots := strings.TrimSpace(s.StudySlotsJSON)
	if studySlots == "" {
		studySlots = "[]"
	}
	mode := strings.TrimSpace(s.PromptCompressionMode)
	if mode == "" {
		mode = "OVER_LIMIT"
	}
	rate := s.PromptCompressionRate
	if rate <= 0 || rate > 1.0 {
		rate = 0.80
	}
	prefLang := strings.ToLower(strings.TrimSpace(s.PreferredLanguage))
	if prefLang == "" {
		prefLang = "english"
	}
	rateLimitStrategy := strings.ToUpper(strings.TrimSpace(s.RateLimitStrategy))
	if rateLimitStrategy != models.RateLimitStrategyPaced {
		rateLimitStrategy = models.RateLimitStrategyStandard
	}

	logLevel := strings.ToUpper(strings.TrimSpace(s.LogLevel))
	if logLevel != "DEBUG" && logLevel != "WARN" && logLevel != "WARNING" && logLevel != "ERROR" {
		logLevel = "INFO"
	}

	detailLevel := strings.ToLower(strings.TrimSpace(s.NotesDetailLevel))
	switch detailLevel {
	case "briefing", "exec_summary", "concept_card", "cheatsheet", "feynman", "detailed", "concise", "bullet", "summary":
		// valid
	default:
		detailLevel = "briefing"
	}
	modelTier := strings.ToLower(strings.TrimSpace(s.NotesModelTier))
	if modelTier != "heavy" {
		modelTier = "fast"
	}

	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(`
		INSERT INTO user_settings (id, max_flashcards_per_session, study_start_time, study_end_time, study_slots_json, reminders_enabled, show_reward_notifications, ask_profile_on_startup, active_profile_id, cloud_sync_url, cloud_api_token, theme, rag_enabled, rag_notebook_chapter, rag_entire_notebook, rag_queue_study, default_remedial_strategy, classroom_code, student_username, analytics_enabled, anonymous_user_id, target_session_words, min_session_words, max_active_notebooks, quiz_question_count, quiz_passing_score, tutor_style, llm_prompt_logging, log_level, prompt_compression_mode, prompt_compression_rate, preferred_language, auto_generate_study_notes, notes_detail_level, notes_model_tier, show_recap_before_reading, quiz_synthesis_mode, rate_limit_strategy)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			max_flashcards_per_session = excluded.max_flashcards_per_session,
			study_start_time = excluded.study_start_time,
			study_end_time = excluded.study_end_time,
			study_slots_json = excluded.study_slots_json,
			reminders_enabled = excluded.reminders_enabled,
			show_reward_notifications = excluded.show_reward_notifications,
			ask_profile_on_startup = excluded.ask_profile_on_startup,
			active_profile_id = excluded.active_profile_id,
			cloud_sync_url = excluded.cloud_sync_url,
			cloud_api_token = excluded.cloud_api_token,
			theme = excluded.theme,
			rag_enabled = excluded.rag_enabled,
			rag_notebook_chapter = excluded.rag_notebook_chapter,
			rag_entire_notebook = excluded.rag_entire_notebook,
			rag_queue_study = excluded.rag_queue_study,
			default_remedial_strategy = excluded.default_remedial_strategy,
			classroom_code = excluded.classroom_code,
			student_username = CASE WHEN excluded.student_username != '' THEN excluded.student_username ELSE user_settings.student_username END,
			analytics_enabled = excluded.analytics_enabled,
			anonymous_user_id = CASE WHEN excluded.anonymous_user_id != '' THEN excluded.anonymous_user_id ELSE user_settings.anonymous_user_id END,
			target_session_words = excluded.target_session_words,
			min_session_words = excluded.min_session_words,
			max_active_notebooks = excluded.max_active_notebooks,
			quiz_question_count = excluded.quiz_question_count,
			quiz_passing_score = excluded.quiz_passing_score,
			tutor_style = excluded.tutor_style,
			llm_prompt_logging = excluded.llm_prompt_logging,
			log_level = excluded.log_level,
			prompt_compression_mode = excluded.prompt_compression_mode,
			prompt_compression_rate = excluded.prompt_compression_rate,
			preferred_language = excluded.preferred_language,
			auto_generate_study_notes = excluded.auto_generate_study_notes,
			notes_detail_level = excluded.notes_detail_level,
			notes_model_tier = excluded.notes_model_tier,
			show_recap_before_reading = excluded.show_recap_before_reading,
			quiz_synthesis_mode = excluded.quiz_synthesis_mode,
			rate_limit_strategy = excluded.rate_limit_strategy,
			updated_at = CURRENT_TIMESTAMP
	`, s.MaxFlashcardsPerSession, s.StudyStartTime, s.StudyEndTime, studySlots, s.RemindersEnabled, s.ShowRewardNotifications, s.AskProfileOnStartup, activeProfileID, s.CloudSyncURL, s.CloudAPIToken, theme, s.RAGEnabled, s.RAGNotebookChapter, s.RAGEntireNotebook, s.RAGQueueStudy, strategy, s.ClassroomCode, s.StudentUsername, s.AnalyticsEnabled, s.AnonymousUserID, targetWords, minWords, maxActive, quizCount, passingScore, tutorStyle, s.LLMPromptLogging, logLevel, mode, rate, prefLang, s.AutoGenerateStudyNotes, detailLevel, modelTier, s.ShowRecapBeforeReading, s.QuizSynthesisMode, rateLimitStrategy)
	if err != nil {
		return err
	}

	if s.ActiveProfileID != "" {
		_, err = tx.Exec(`
			UPDATE study_profiles
			SET target_session_words = ?,
			    min_session_words = ?,
			    theme = ?,
			    max_flashcards_per_session = ?,
			    max_active_notebooks = ?,
			    default_remedial_strategy = ?,
			    quiz_question_count = ?,
			    quiz_passing_score = ?,
			    tutor_style = ?
			WHERE id = ?
		`, targetWords, minWords, theme, s.MaxFlashcardsPerSession, maxActive, strategy, quizCount, passingScore, tutorStyle, s.ActiveProfileID)
		if err != nil {
			return err
		}
	}

	return tx.Commit()
}

// UpdateStudyNotesSettings updates auto_generate_study_notes, notes_detail_level, and show_recap_before_reading in user_settings.
func (r *Repository) UpdateStudyNotesSettings(autoGenerate bool, detailLevel string, showRecap bool) error {
	detailLevel = strings.ToLower(strings.TrimSpace(detailLevel))
	switch detailLevel {
	case "briefing", "exec_summary", "concept_card", "cheatsheet", "feynman", "detailed", "concise", "bullet", "summary":
		// valid
	default:
		detailLevel = "briefing"
	}

	_, err := r.db.Exec(`
		UPDATE user_settings
		SET auto_generate_study_notes = ?,
		    notes_detail_level = ?,
		    notes_model_tier = 'fast',
		    show_recap_before_reading = ?,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = 1
	`, autoGenerate, detailLevel, showRecap)
	return err
}

// GetStudyNotesSettings returns the notes auto generation toggle, detail level, and show recap toggle directly from user_settings.
func (r *Repository) GetStudyNotesSettings() (bool, string, bool, error) {
	var autoGenerate bool
	var detailLevel string
	var showRecap bool
	err := r.db.QueryRow(`
		SELECT COALESCE(auto_generate_study_notes, 0), COALESCE(notes_detail_level, 'briefing'), COALESCE(show_recap_before_reading, 1)
		FROM user_settings
		WHERE id = 1
	`).Scan(&autoGenerate, &detailLevel, &showRecap)
	if err == sql.ErrNoRows {
		return false, "briefing", true, nil
	}
	return autoGenerate, detailLevel, showRecap, err
}

// NormalizeQuizSynthesisMode maps current and legacy quiz_synthesis_mode values
// onto the two mutually exclusive recall modes: "quiz_only" or "examiner_only".
func NormalizeQuizSynthesisMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "examiner_only", "feynman_only":
		return "examiner_only"
	default:
		return "quiz_only"
	}
}

// GetEffectiveQuizSynthesisMode returns the notebook's quiz_synthesis_mode override if set,
// otherwise falls back to the global user_settings.quiz_synthesis_mode.
func (r *Repository) GetEffectiveQuizSynthesisMode(notebookID string) string {
	if notebookID != "" {
		var prefsJSON string
		err := r.db.QueryRow(`SELECT COALESCE(preferences_json, '{}') FROM notebooks WHERE id = ?`, notebookID).Scan(&prefsJSON)
		if err == nil && prefsJSON != "" && prefsJSON != "{}" {
			var prefs map[string]string
			if json.Unmarshal([]byte(prefsJSON), &prefs) == nil {
				if raw, ok := prefs["quiz_synthesis_mode"]; ok && strings.TrimSpace(raw) != "" {
					return NormalizeQuizSynthesisMode(raw)
				}
			}
		}
	}
	settings, err := r.GetUserSettings()
	if err != nil || settings.QuizSynthesisMode == "" {
		return "quiz_only"
	}
	return NormalizeQuizSynthesisMode(settings.QuizSynthesisMode)
}

// SetNotebookQuizSynthesisMode sets or clears the per-notebook quiz_synthesis_mode override.
func (r *Repository) SetNotebookQuizSynthesisMode(notebookID, mode string) error {
	mode = strings.ToLower(strings.TrimSpace(mode))
	var prefsJSON string
	if err := r.db.QueryRow(`SELECT COALESCE(preferences_json, '{}') FROM notebooks WHERE id = ?`, notebookID).Scan(&prefsJSON); err != nil {
		return fmt.Errorf("failed to read notebook preferences: %w", err)
	}
	prefs := make(map[string]string)
	if strings.TrimSpace(prefsJSON) != "" && strings.TrimSpace(prefsJSON) != "{}" {
		if err := json.Unmarshal([]byte(prefsJSON), &prefs); err != nil {
			return fmt.Errorf("failed to parse notebook preferences: %w", err)
		}
	}
	if mode == "" || mode == "inherit" {
		delete(prefs, "quiz_synthesis_mode")
	} else {
		prefs["quiz_synthesis_mode"] = NormalizeQuizSynthesisMode(mode)
	}
	encoded, err := json.Marshal(prefs)
	if err != nil {
		return err
	}
	_, err = r.db.Exec(`UPDATE notebooks SET preferences_json = ? WHERE id = ?`, string(encoded), notebookID)
	return err
}

// HasRemainingTopicStudyTasks returns true if any PENDING or ACTIVE READING/QUIZ tasks remain for topicID.
func (r *Repository) HasRemainingTopicStudyTasks(topicID string) (bool, error) {
	var count int
	err := r.db.QueryRow(`
		SELECT COUNT(*) FROM study_queue
		WHERE topic_id = ?
		  AND status IN ('PENDING', 'ACTIVE')
		  AND task_type IN ('READING', 'QUIZ')
	`, topicID).Scan(&count)
	return count > 0, err
}

// SetLastSyncedAt updates the last_synced_at timestamp after a successful cloud sync.
// ponytail: dedicated single-column UPDATE — keeps sync state out of the full UpdateUserSettings call.
func (r *Repository) SetLastSyncedAt(ts int64) error {
	_, err := r.db.Exec(`
		UPDATE user_settings SET last_synced_at = ? WHERE id = 1
	`, ts)
	return err
}

func (r *Repository) GetLLMSettings() (*models.LLMSettings, error) {
	rows, err := r.db.Query(`
		SELECT tier, provider, base_url, model, timeout_ms, max_input_tokens, max_output_tokens, api_key_source, COALESCE(has_api_key, 0)
		FROM llm_settings
		WHERE tier IN ('fast', 'heavy')
	`)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			log.Printf("warning: failed to close LLM settings rows: %v", closeErr)
		}
	}()

	settings := defaultLLMSettings()
	seenFast := false
	seenHeavy := false
	for rows.Next() {
		var tier models.LLMTierSettings
		if err := rows.Scan(&tier.Tier, &tier.Provider, &tier.BaseURL, &tier.Model, &tier.TimeoutMs, &tier.MaxInputTokens, &tier.MaxOutputTokens, &tier.APIKeySource, &tier.HasAPIKey); err != nil {
			return nil, err
		}
		tier = normalizeLLMTierSettings(tier)
		switch tier.Tier {
		case llmTierFast:
			settings.Fast = tier
			seenFast = true
		case llmTierHeavy:
			settings.Heavy = tier
			seenHeavy = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !seenFast {
		settings.Fast = defaultLLMTier(llmTierFast)
	}
	if !seenHeavy {
		settings.Heavy = defaultLLMTier(llmTierHeavy)
	}
	settings.UseSameForHeavy = sameLLMConfig(settings.Fast, settings.Heavy)
	return &settings, nil
}

func (r *Repository) UpdateLLMSettings(settings models.LLMSettings) error {
	fast := normalizeLLMTierSettings(settings.Fast)
	fast.Tier = llmTierFast
	heavy := normalizeLLMTierSettings(settings.Heavy)
	heavy.Tier = llmTierHeavy
	if settings.UseSameForHeavy {
		heavy.Provider = fast.Provider
		heavy.BaseURL = fast.BaseURL
		heavy.Model = fast.Model
		heavy.TimeoutMs = fast.TimeoutMs
		heavy.MaxInputTokens = fast.MaxInputTokens
		heavy.MaxOutputTokens = fast.MaxOutputTokens
		heavy.APIKeySource = fast.APIKeySource
		heavy.HasAPIKey = fast.HasAPIKey
	}

	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, tier := range []models.LLMTierSettings{fast, heavy} {
		if _, err := tx.Exec(`
			INSERT INTO llm_settings (tier, provider, base_url, model, timeout_ms, max_input_tokens, max_output_tokens, api_key_source, has_api_key)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(tier) DO UPDATE SET
				provider = excluded.provider,
				base_url = excluded.base_url,
				model = excluded.model,
				timeout_ms = excluded.timeout_ms,
				max_input_tokens = excluded.max_input_tokens,
				max_output_tokens = excluded.max_output_tokens,
				api_key_source = excluded.api_key_source,
				has_api_key = excluded.has_api_key,
				updated_at = CURRENT_TIMESTAMP
		`, tier.Tier, tier.Provider, tier.BaseURL, tier.Model, tier.TimeoutMs, tier.MaxInputTokens, tier.MaxOutputTokens, tier.APIKeySource, tier.HasAPIKey); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Repository) MarkLLMKeyStored(tier string, stored bool) error {
	tier = normalizeLLMTier(tier)
	if tier == "" {
		return fmt.Errorf("llm tier is required")
	}
	_, err := r.db.Exec(`
		UPDATE llm_settings
		SET has_api_key = ?, api_key_source = 'keyring', updated_at = CURRENT_TIMESTAMP
		WHERE tier = ?
	`, stored, tier)
	return err
}

func defaultLLMSettings() models.LLMSettings {
	return models.LLMSettings{
		UseSameForHeavy: true,
		Fast:            defaultLLMTier(llmTierFast),
		Heavy:           defaultLLMTier(llmTierHeavy),
	}
}

func defaultLLMTier(tier string) models.LLMTierSettings {
	timeout := 60000
	if tier == llmTierHeavy {
		timeout = 90000
	}
	return models.LLMTierSettings{
		Tier:            tier,
		Provider:        "groq",
		BaseURL:         "https://api.groq.com/openai/v1",
		Model:           "openai/gpt-oss-120b",
		TimeoutMs:       timeout,
		MaxInputTokens:  4000,
		MaxOutputTokens: 1000,
		APIKeySource:    "keyring",
		HasAPIKey:       false,
	}
}

func normalizeLLMTierSettings(tier models.LLMTierSettings) models.LLMTierSettings {
	tier.Tier = normalizeLLMTier(tier.Tier)
	if tier.Tier == "" {
		tier.Tier = llmTierFast
	}
	tier.Provider = strings.TrimSpace(strings.ToLower(tier.Provider))
	if tier.Provider == "" {
		tier.Provider = "custom"
	}
	tier.BaseURL = strings.TrimSpace(tier.BaseURL)
	if tier.BaseURL == "" {
		tier.BaseURL = defaultBaseURLForProvider(tier.Provider)
	}
	tier.Model = strings.TrimSpace(tier.Model)
	if tier.Model == "" {
		tier.Model = defaultModelForProvider(tier.Provider)
	}
	if tier.TimeoutMs <= 0 {
		tier.TimeoutMs = 30000
	}
	if tier.MaxInputTokens <= 0 {
		tier.MaxInputTokens = 4000
	}
	if tier.MaxOutputTokens <= 0 {
		tier.MaxOutputTokens = 1000
	}
	tier.APIKeySource = strings.TrimSpace(strings.ToLower(tier.APIKeySource))
	if tier.APIKeySource == "" {
		tier.APIKeySource = "keyring"
	}
	return tier
}

func normalizeLLMTier(tier string) string {
	tier = strings.TrimSpace(strings.ToLower(tier))
	switch tier {
	case llmTierFast, llmTierHeavy:
		return tier
	default:
		return ""
	}
}

func defaultBaseURLForProvider(provider string) string {
	switch provider {
	case "gemini":
		return "https://generativelanguage.googleapis.com/v1beta/openai"
	case "groq":
		return "https://api.groq.com/openai/v1"
	case "openai":
		return "https://api.openai.com/v1"
	case "openrouter":
		return "https://openrouter.ai/api/v1"
	default:
		return ""
	}
}

func defaultModelForProvider(provider string) string {
	switch provider {
	case "gemini":
		return "gemini-flash-lite-latest"
	case "groq":
		return "openai/gpt-oss-120b"
	case "openai":
		return "gpt-4.1-mini"
	case "openrouter":
		return "openrouter/free"
	default:
		return ""
	}
}

func sameLLMConfig(a, b models.LLMTierSettings) bool {
	return strings.EqualFold(a.Provider, b.Provider) &&
		strings.TrimSpace(a.BaseURL) == strings.TrimSpace(b.BaseURL) &&
		strings.TrimSpace(a.Model) == strings.TrimSpace(b.Model) &&
		a.TimeoutMs == b.TimeoutMs &&
		a.MaxInputTokens == b.MaxInputTokens &&
		a.MaxOutputTokens == b.MaxOutputTokens &&
		strings.EqualFold(a.APIKeySource, b.APIKeySource) &&
		a.HasAPIKey == b.HasAPIKey
}

// GetProfiles retrieves all study profiles.
func (r *Repository) GetProfiles() ([]models.StudyProfile, error) {
	rows, err := r.db.Query(`
		SELECT id, name, deadline_at, created_at, COALESCE(classroom_code, ''), COALESCE(student_username, ''), COALESCE(cloud_api_token, ''),
		       COALESCE(pomo_duration_sec, 1500), COALESCE(pomo_break_sec, 300), COALESCE(pomo_music_path, ''), COALESCE(pomo_shuffle, 0),
		       target_session_words, min_session_words, COALESCE(theme, ''), max_flashcards_per_session, max_active_notebooks,
		       COALESCE(default_remedial_strategy, ''), quiz_question_count, quiz_passing_score, COALESCE(tutor_style, ''),
		       COALESCE(inherited_flashcard_profile_ids_json, '[]')
		FROM study_profiles
		ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			log.Printf("warning: failed to close profiles rows: %v", closeErr)
		}
	}()

	profiles := make([]models.StudyProfile, 0)
	for rows.Next() {
		var p models.StudyProfile
		var targetWords, minWords, maxCards, maxActive, quizCount, quizScore sql.NullInt64
		var inheritedJSON sql.NullString
		if err := rows.Scan(
			&p.ID, &p.Name, &p.DeadlineAt, &p.CreatedAt, &p.ClassroomCode, &p.StudentUsername, &p.CloudAPIToken,
			&p.PomoDurationSec, &p.PomoBreakSec, &p.PomoMusicPath, &p.PomoShuffle,
			&targetWords, &minWords, &p.Theme, &maxCards, &maxActive,
			&p.DefaultRemedialStrategy, &quizCount, &quizScore, &p.TutorStyle,
			&inheritedJSON,
		); err != nil {
			return nil, err
		}
		if targetWords.Valid {
			v := int(targetWords.Int64)
			p.TargetSessionWords = &v
		}
		if minWords.Valid {
			v := int(minWords.Int64)
			p.MinSessionWords = &v
		}
		if maxCards.Valid {
			v := int(maxCards.Int64)
			p.MaxFlashcardsPerSession = &v
		}
		if maxActive.Valid {
			v := int(maxActive.Int64)
			p.MaxActiveNotebooks = &v
		}
		if quizCount.Valid {
			v := int(quizCount.Int64)
			p.QuizQuestionCount = &v
		}
		if quizScore.Valid {
			v := int(quizScore.Int64)
			p.QuizPassingScore = &v
		}
		p.InheritedFlashcardProfileIDs = make([]string, 0)
		if inheritedJSON.Valid && strings.TrimSpace(inheritedJSON.String) != "" {
			p.InheritedFlashcardProfileIDsJSON = inheritedJSON.String
			_ = json.Unmarshal([]byte(inheritedJSON.String), &p.InheritedFlashcardProfileIDs)
		}
		profiles = append(profiles, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return profiles, nil
}

// GetProfileByID retrieves a specific profile by ID.
func (r *Repository) GetProfileByID(id string) (*models.StudyProfile, error) {
	var p models.StudyProfile
	var targetWords, minWords, maxCards, maxActive, quizCount, quizScore sql.NullInt64
	var inheritedJSON sql.NullString
	err := r.db.QueryRow(`
		SELECT id, name, deadline_at, created_at, COALESCE(classroom_code, ''), COALESCE(student_username, ''), COALESCE(cloud_api_token, ''),
		       COALESCE(pomo_duration_sec, 1500), COALESCE(pomo_break_sec, 300), COALESCE(pomo_music_path, ''), COALESCE(pomo_shuffle, 0),
		       target_session_words, min_session_words, COALESCE(theme, ''), max_flashcards_per_session, max_active_notebooks,
		       COALESCE(default_remedial_strategy, ''), quiz_question_count, quiz_passing_score, COALESCE(tutor_style, ''),
		       COALESCE(inherited_flashcard_profile_ids_json, '[]')
		FROM study_profiles
		WHERE id = ?
	`, id).Scan(
		&p.ID, &p.Name, &p.DeadlineAt, &p.CreatedAt, &p.ClassroomCode, &p.StudentUsername, &p.CloudAPIToken,
		&p.PomoDurationSec, &p.PomoBreakSec, &p.PomoMusicPath, &p.PomoShuffle,
		&targetWords, &minWords, &p.Theme, &maxCards, &maxActive,
		&p.DefaultRemedialStrategy, &quizCount, &quizScore, &p.TutorStyle,
		&inheritedJSON,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if targetWords.Valid {
		v := int(targetWords.Int64)
		p.TargetSessionWords = &v
	}
	if minWords.Valid {
		v := int(minWords.Int64)
		p.MinSessionWords = &v
	}
	if maxCards.Valid {
		v := int(maxCards.Int64)
		p.MaxFlashcardsPerSession = &v
	}
	if maxActive.Valid {
		v := int(maxActive.Int64)
		p.MaxActiveNotebooks = &v
	}
	if quizCount.Valid {
		v := int(quizCount.Int64)
		p.QuizQuestionCount = &v
	}
	if quizScore.Valid {
		v := int(quizScore.Int64)
		p.QuizPassingScore = &v
	}
	p.InheritedFlashcardProfileIDs = make([]string, 0)
	if inheritedJSON.Valid && strings.TrimSpace(inheritedJSON.String) != "" {
		p.InheritedFlashcardProfileIDsJSON = inheritedJSON.String
		_ = json.Unmarshal([]byte(inheritedJSON.String), &p.InheritedFlashcardProfileIDs)
	}
	return &p, nil
}

// CreateProfile creates a new study profile.
func (r *Repository) CreateProfile(p models.StudyProfile) error {
	dur := p.PomoDurationSec
	if dur <= 0 {
		dur = 1500
	}
	brk := p.PomoBreakSec
	if brk < 0 {
		brk = 300
	}
	inheritedJSON := p.InheritedFlashcardProfileIDsJSON
	if inheritedJSON == "" && len(p.InheritedFlashcardProfileIDs) > 0 {
		if bytes, err := json.Marshal(p.InheritedFlashcardProfileIDs); err == nil {
			inheritedJSON = string(bytes)
		}
	}
	if inheritedJSON == "" {
		inheritedJSON = "[]"
	}

	_, err := r.db.Exec(`
		INSERT INTO study_profiles (
			id, name, deadline_at, classroom_code, student_username, cloud_api_token,
			pomo_duration_sec, pomo_break_sec, pomo_music_path, pomo_shuffle,
			target_session_words, min_session_words, theme, max_flashcards_per_session,
			max_active_notebooks, default_remedial_strategy,
			quiz_question_count, quiz_passing_score, tutor_style, inherited_flashcard_profile_ids_json
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, p.ID, p.Name, p.DeadlineAt, p.ClassroomCode, p.StudentUsername, p.CloudAPIToken,
		dur, brk, p.PomoMusicPath, p.PomoShuffle,
		p.TargetSessionWords, p.MinSessionWords, p.Theme, p.MaxFlashcardsPerSession,
		p.MaxActiveNotebooks, p.DefaultRemedialStrategy,
		p.QuizQuestionCount, p.QuizPassingScore, p.TutorStyle, inheritedJSON)
	return err
}

// UpdateProfile updates an existing profile metadata and settings.
func (r *Repository) UpdateProfile(p models.StudyProfile) error {
	inheritedJSON := p.InheritedFlashcardProfileIDsJSON
	if inheritedJSON == "" && len(p.InheritedFlashcardProfileIDs) > 0 {
		if bytes, err := json.Marshal(p.InheritedFlashcardProfileIDs); err == nil {
			inheritedJSON = string(bytes)
		}
	}
	if inheritedJSON == "" {
		inheritedJSON = "[]"
	}

	_, err := r.db.Exec(`
		UPDATE study_profiles
		SET name = ?,
		    deadline_at = ?,
		    target_session_words = ?,
		    min_session_words = ?,
		    theme = ?,
		    max_flashcards_per_session = ?,
		    max_active_notebooks = ?,
		    default_remedial_strategy = ?,
		    quiz_question_count = ?,
		    quiz_passing_score = ?,
		    tutor_style = ?,
		    inherited_flashcard_profile_ids_json = ?
		WHERE id = ?
	`, p.Name, p.DeadlineAt, p.TargetSessionWords, p.MinSessionWords, p.Theme, p.MaxFlashcardsPerSession,
		p.MaxActiveNotebooks, p.DefaultRemedialStrategy,
		p.QuizQuestionCount, p.QuizPassingScore, p.TutorStyle, inheritedJSON, p.ID)
	return err
}

// SetProfileFlashcardInheritance updates the list of profile IDs whose due flashcards are inherited into profileID's daily queue.
func (r *Repository) SetProfileFlashcardInheritance(profileID string, inheritedIDs []string) error {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return fmt.Errorf("profileID cannot be empty")
	}
	clean := make([]string, 0, len(inheritedIDs))
	seen := make(map[string]bool)
	for _, id := range inheritedIDs {
		id = strings.TrimSpace(id)
		if id != "" && id != profileID && !seen[id] {
			seen[id] = true
			clean = append(clean, id)
		}
	}
	bytes, err := json.Marshal(clean)
	if err != nil {
		return fmt.Errorf("failed to marshal inherited profile IDs: %w", err)
	}
	_, err = r.db.Exec(`
		UPDATE study_profiles
		SET inherited_flashcard_profile_ids_json = ?
		WHERE id = ?
	`, string(bytes), profileID)
	return err
}

// GetAllowedFlashcardProfileIDs returns the list of profile IDs allowed for flashcard reviews
// for activeProfileID: [activeProfileID] + any inherited profile IDs.
// If activeProfileID is empty, it returns nil.
func (r *Repository) GetAllowedFlashcardProfileIDs(activeProfileID string) ([]string, error) {
	activeProfileID = strings.TrimSpace(activeProfileID)
	if activeProfileID == "" {
		return nil, nil
	}
	var rawJSON sql.NullString
	err := r.db.QueryRow(`
		SELECT COALESCE(inherited_flashcard_profile_ids_json, '[]')
		FROM study_profiles
		WHERE id = ?
	`, activeProfileID).Scan(&rawJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return []string{activeProfileID}, nil
	}
	if err != nil {
		return nil, err
	}

	allowedMap := make(map[string]bool)
	allowedMap[activeProfileID] = true
	allowedList := []string{activeProfileID}

	if rawJSON.Valid && strings.TrimSpace(rawJSON.String) != "" {
		var inherited []string
		if err := json.Unmarshal([]byte(rawJSON.String), &inherited); err == nil {
			for _, id := range inherited {
				id = strings.TrimSpace(id)
				if id != "" && !allowedMap[id] {
					allowedMap[id] = true
					allowedList = append(allowedList, id)
				}
			}
		}
	}
	return allowedList, nil
}

// UpdateProfilePomoSettings updates the Pomodoro focus and audio settings for a profile.
func (r *Repository) UpdateProfilePomoSettings(profileID string, durationSec, breakSec int, musicPath string, shuffle bool) error {
	if durationSec <= 0 {
		durationSec = 1500
	}
	if breakSec < 0 {
		breakSec = 300
	}
	_, err := r.db.Exec(`
		UPDATE study_profiles
		SET pomo_duration_sec = ?, pomo_break_sec = ?, pomo_music_path = ?, pomo_shuffle = ?
		WHERE id = ?
	`, durationSec, breakSec, musicPath, shuffle, profileID)
	return err
}

// UpdateProfileCloudCredentials updates the cloud credentials for a specific profile.
func (r *Repository) UpdateProfileCloudCredentials(profileID, classroomCode, studentUsername, cloudAPIToken string) error {
	_, err := r.db.Exec(`
		UPDATE study_profiles
		SET classroom_code = ?, student_username = ?, cloud_api_token = ?
		WHERE id = ?
	`, classroomCode, studentUsername, cloudAPIToken, profileID)
	return err
}

// DeleteProfile deletes a profile atomically.
func (r *Repository) DeleteProfile(id string) error {
	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("DeleteProfile: failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`UPDATE notebooks SET profile_id = NULL WHERE profile_id = ?`, id); err != nil {
		return fmt.Errorf("DeleteProfile: failed to unlink notebooks: %w", err)
	}
	if _, err := tx.Exec(`UPDATE user_settings SET active_profile_id = NULL WHERE active_profile_id = ?`, id); err != nil {
		return fmt.Errorf("DeleteProfile: failed to unlink user_settings: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM study_profiles WHERE id = ?`, id); err != nil {
		return fmt.Errorf("DeleteProfile: failed to delete profile: %w", err)
	}
	return tx.Commit()
}

func (r *Repository) GetRemedialStrategy() (string, error) {
	var strategy string
	err := r.db.QueryRow(
		`SELECT COALESCE(default_remedial_strategy, 'FAST') FROM user_settings WHERE id = 1`,
	).Scan(&strategy)
	if err == sql.ErrNoRows {
		return "FAST", nil
	}
	if err != nil {
		return "", err
	}
	if strategy == "" {
		return "FAST", nil
	}
	return strategy, nil
}

// GetExtensionConfig retrieves the serialized JSON configuration for extensions from user_settings.
func (r *Repository) GetExtensionConfig() (string, error) {
	var config string
	err := r.db.QueryRow(`SELECT COALESCE(extension_settings, '{}') FROM user_settings WHERE id = 1`).Scan(&config)
	if err == sql.ErrNoRows {
		return "{}", nil
	}
	if err != nil {
		return "{}", err
	}
	if strings.TrimSpace(config) == "" {
		return "{}", nil
	}
	return config, nil
}

// SaveExtensionConfig persists the serialized JSON configuration for extensions to user_settings.
func (r *Repository) SaveExtensionConfig(configJSON string) error {
	trimmed := strings.TrimSpace(configJSON)
	if trimmed == "" {
		trimmed = "{}"
	}
	_, err := r.db.Exec(`UPDATE user_settings SET extension_settings = ? WHERE id = 1`, trimmed)
	return err
}

// GetLLMPromptLogging returns the persisted LLM prompt logging boolean from user_settings.
func (r *Repository) GetLLMPromptLogging() (bool, error) {
	var enabled bool
	err := r.db.QueryRow(`SELECT COALESCE(llm_prompt_logging, 0) FROM user_settings WHERE id = 1`).Scan(&enabled)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return enabled, err
}

// SetLLMPromptLogging persists the LLM prompt logging toggle state into user_settings.
func (r *Repository) SetLLMPromptLogging(enabled bool) error {
	_, err := r.db.Exec(`UPDATE user_settings SET llm_prompt_logging = ? WHERE id = 1`, enabled)
	return err
}

// GetLogLevel returns the persisted log level string from user_settings.
func (r *Repository) GetLogLevel() (string, error) {
	var level string
	err := r.db.QueryRow(`SELECT COALESCE(log_level, 'INFO') FROM user_settings WHERE id = 1`).Scan(&level)
	if err == sql.ErrNoRows {
		return "INFO", nil
	}
	if err != nil {
		return "INFO", err
	}
	level = strings.ToUpper(strings.TrimSpace(level))
	if level == "" {
		return "INFO", nil
	}
	return level, nil
}

// SetLogLevel persists the log level string into user_settings.
func (r *Repository) SetLogLevel(level string) error {
	level = strings.ToUpper(strings.TrimSpace(level))
	if level != "DEBUG" && level != "WARN" && level != "WARNING" && level != "ERROR" {
		level = "INFO"
	}
	_, err := r.db.Exec(`UPDATE user_settings SET log_level = ? WHERE id = 1`, level)
	return err
}

// GetSessionCache retrieves the HMAC-signed session cache blob from user_settings.
func (r *Repository) GetSessionCache() (string, error) {
	var cache string
	err := r.db.QueryRow(`SELECT COALESCE(session_cache_json, '') FROM user_settings WHERE id = 1`).Scan(&cache)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return cache, err
}

// SetSessionCache persists or clears the HMAC-signed session cache blob in user_settings.
func (r *Repository) SetSessionCache(cacheJSON string) error {
	_, err := r.db.Exec(`UPDATE user_settings SET session_cache_json = ? WHERE id = 1`, strings.TrimSpace(cacheJSON))
	return err
}

// GetPreferredLanguage returns the user's preferred language from user_settings.
func (r *Repository) GetPreferredLanguage() (string, error) {
	var lang string
	err := r.db.QueryRow(`SELECT COALESCE(preferred_language, 'english') FROM user_settings WHERE id = 1`).Scan(&lang)
	if err == sql.ErrNoRows || lang == "" {
		return "english", nil
	}
	return strings.ToLower(strings.TrimSpace(lang)), err
}

// SetPreferredLanguage updates the user's preferred language in user_settings.
func (r *Repository) SetPreferredLanguage(lang string) error {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang == "" {
		lang = "english"
	}
	_, err := r.db.Exec(`UPDATE user_settings SET preferred_language = ?, updated_at = CURRENT_TIMESTAMP WHERE id = 1`, lang)
	return err
}

