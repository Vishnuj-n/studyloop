package db

import (
	"path/filepath"
	"testing"

	"ai-tutor/internal/models"
)

func TestGetOrCreateFlashcardsForTopicScopesBySourceChunk(t *testing.T) {
	tempDB := filepath.Join(t.TempDir(), "flashcard-scope.db")
	repo, err := Init(tempDB, "")
	if err != nil {
		t.Fatalf("failed to init test db: %v", err)
	}
	defer func() { _ = repo.Close() }()

	const topicID = "topic-ch1"
	if err := repo.EnsureTopic(topicID, "Chapter 1"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if _, err := repo.ExecForTest(`
		INSERT INTO chunks (id, topic_id, chunk_text, page_num) VALUES
			('chunk-s1-p1', ?, 'Session 1 page 1', 1),
			('chunk-s1-p2', ?, 'Session 1 page 2', 2),
			('chunk-s2-p5', ?, 'Session 2 page 5', 5)
	`, topicID, topicID, topicID); err != nil {
		t.Fatalf("failed to seed chunks: %v", err)
	}

	defaultState := models.FlashcardState{StateCode: 2, Stability: 1.0, Difficulty: 5.0}

	// Session 1 inserts cards for chunks 1-2.
	s1Cards := []models.Flashcard{
		{ID: "c-s1-1", TopicID: topicID, SourceChunkID: "chunk-s1-p1", Prompt: "Q1", Answer: "A1", DueAt: 1000},
		{ID: "c-s1-2", TopicID: topicID, SourceChunkID: "chunk-s1-p2", Prompt: "Q2", Answer: "A2", DueAt: 1000},
	}
	s1States := map[string]models.FlashcardState{"c-s1-1": defaultState, "c-s1-2": defaultState}
	gotS1, existingS1, err := repo.GetOrCreateFlashcardsForTopic(topicID, s1Cards, s1States)
	if err != nil {
		t.Fatalf("session 1 GetOrCreateFlashcardsForTopic failed: %v", err)
	}
	if existingS1 {
		t.Fatalf("expected session 1 existing=false, got true")
	}
	if len(gotS1) != 2 {
		t.Fatalf("expected 2 session 1 cards, got %d", len(gotS1))
	}

	// Session 2 inserts cards for chunk 5 in the SAME topic — must NOT discard session 2 cards.
	s2Cards := []models.Flashcard{
		{ID: "c-s2-1", TopicID: topicID, SourceChunkID: "chunk-s2-p5", Prompt: "Q3", Answer: "A3", DueAt: 2000},
	}
	s2States := map[string]models.FlashcardState{"c-s2-1": defaultState}
	gotS2, existingS2, err := repo.GetOrCreateFlashcardsForTopic(topicID, s2Cards, s2States)
	if err != nil {
		t.Fatalf("session 2 GetOrCreateFlashcardsForTopic failed: %v", err)
	}
	if existingS2 {
		t.Fatalf("expected session 2 existing=false, got true")
	}
	if len(gotS2) != 1 || gotS2[0].ID != "c-s2-1" {
		t.Fatalf("expected session 2 card c-s2-1, got %+v", gotS2)
	}

	total, err := repo.CountFlashcardsForTopic(topicID)
	if err != nil {
		t.Fatalf("CountFlashcardsForTopic failed: %v", err)
	}
	if total != 3 {
		t.Fatalf("expected 3 total cards across both reading sessions, got %d", total)
	}

	// Re-running session 1 chunks must return existing cards without duplicating.
	dupCards := []models.Flashcard{
		{ID: "c-s1-dup", TopicID: topicID, SourceChunkID: "chunk-s1-p1", Prompt: "Dup Q", Answer: "Dup A", DueAt: 3000},
	}
	dupStates := map[string]models.FlashcardState{"c-s1-dup": defaultState}
	gotDup, existingDup, err := repo.GetOrCreateFlashcardsForTopic(topicID, dupCards, dupStates)
	if err != nil {
		t.Fatalf("duplicate chunk GetOrCreateFlashcardsForTopic failed: %v", err)
	}
	if !existingDup {
		t.Fatalf("expected existing=true for already-covered source_chunk_id, got false")
	}
	if len(gotDup) != 1 || gotDup[0].ID != "c-s1-1" {
		t.Fatalf("expected existing card c-s1-1, got %+v", gotDup)
	}

	// Page-range lookup returns only cards in that range.
	byRange, err := repo.GetFlashcardsForTopicByPageRange(topicID, 4, 6)
	if err != nil {
		t.Fatalf("GetFlashcardsForTopicByPageRange failed: %v", err)
	}
	if len(byRange) != 1 || byRange[0].ID != "c-s2-1" {
		t.Fatalf("expected only c-s2-1 in pages 4-6, got %+v", byRange)
	}
}

func TestDeleteFSRSCardsByPageRangeTxPreservesOtherSessions(t *testing.T) {
	tempDB := filepath.Join(t.TempDir(), "flashcard-delete-scope.db")
	repo, err := Init(tempDB, "")
	if err != nil {
		t.Fatalf("failed to init test db: %v", err)
	}
	defer func() { _ = repo.Close() }()

	const topicID = "topic-ch2"
	if err := repo.EnsureTopic(topicID, "Chapter 2"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if _, err := repo.ExecForTest(`
		INSERT INTO chunks (id, topic_id, chunk_text, page_num) VALUES
			('ch-p2', ?, 'Page 2 text', 2),
			('ch-p5', ?, 'Page 5 text', 5),
			('ch-p9', ?, 'Page 9 text', 9)
	`, topicID, topicID, topicID); err != nil {
		t.Fatalf("failed to seed chunks: %v", err)
	}
	if _, err := repo.ExecForTest(`
		INSERT INTO fsrs_cards (id, topic_id, source_chunk_id, prompt, answer) VALUES
			('card-p2', ?, 'ch-p2', 'P2', 'A2'),
			('card-p5', ?, 'ch-p5', 'P5', 'A5'),
			('card-p9', ?, 'ch-p9', 'P9', 'A9'),
			('card-orphan', ?, NULL, 'Orphan', 'Answer')
	`, topicID, topicID, topicID, topicID); err != nil {
		t.Fatalf("failed to seed cards: %v", err)
	}

	tx, err := repo.Begin()
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if err := repo.DeleteFSRSCardsByPageRangeTx(tx, topicID, 4, 6); err != nil {
		_ = tx.Rollback()
		t.Fatalf("DeleteFSRSCardsByPageRangeTx failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}

	for id, wantExists := range map[string]bool{
		"card-p2":     true,
		"card-p5":     false,
		"card-p9":     true,
		"card-orphan": true,
	} {
		exists, err := repo.FlashcardExistsByID(id)
		if err != nil {
			t.Fatalf("FlashcardExistsByID(%s) failed: %v", id, err)
		}
		if exists != wantExists {
			t.Errorf("card %s: got exists=%v, want %v", id, exists, wantExists)
		}
	}
}
