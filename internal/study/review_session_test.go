package study

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"ai-tutor/internal/db"
	"ai-tutor/internal/models"
	"ai-tutor/internal/scheduler"
)

func TestRecordCardReviewAgainKeepsCardPendingAndLogsFSRS(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	repo, err := db.Init(dbPath, "")
	if err != nil {
		t.Fatalf("failed to init db: %v", err)
	}
	defer func() { _ = repo.Close() }()

	svc := NewStudyService(Config{Repo: repo})

	notebookID := "nb-again-test"
	topicID := "topic-again-test"
	cardID := "card-again-1"
	now := time.Now().Unix()

	if err := repo.EnsureTopic(topicID, "Again Test Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := repo.CreateNotebook(notebookID, "Again Test Notebook", "/tmp/again.pdf", "pdf", "", "", 10, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := repo.LinkNotebookTopics(notebookID, []string{topicID}); err != nil {
		t.Fatalf("LinkNotebookTopics failed: %v", err)
	}

	card := models.Flashcard{
		ID:      cardID,
		TopicID: topicID,
		Prompt:  "Q1",
		Answer:  "A1",
		DueAt:   now - 3600,
	}
	states := map[string]models.FlashcardState{
		cardID: {},
	}
	if err := repo.CreateFlashcards(topicID, []models.Flashcard{card}, states); err != nil {
		t.Fatalf("CreateFlashcards failed: %v", err)
	}

	task, _, err := repo.CreateReviewSession(notebookID)
	if err != nil {
		t.Fatalf("CreateReviewSession failed: %v", err)
	}
	if task == nil {
		t.Fatal("expected review session task to be created")
	}

	// Rate Again (1): card must remain pending in this session, but FSRS review must be recorded.
	remaining, err := svc.RecordCardReview(task.ID, cardID, scheduler.Again)
	if err != nil {
		t.Fatalf("RecordCardReview(Again) failed: %v", err)
	}
	if remaining != 1 {
		t.Fatalf("expected remaining=1 after Again rating, got %d", remaining)
	}

	session, err := svc.GetReviewSession(task.ID)
	if err != nil {
		t.Fatalf("GetReviewSession failed: %v", err)
	}
	if session.Remaining != 1 {
		t.Fatalf("expected reloaded session remaining=1, got %d", session.Remaining)
	}
	if session.CurrentCard == nil || session.CurrentCard.CardID != cardID {
		t.Fatalf("expected card %s to remain pending in session, got %#v", cardID, session.CurrentCard)
	}
	if session.CurrentCard.Status != models.ReviewTaskCardStatusPending {
		t.Fatalf("expected card status pending, got %q", session.CurrentCard.Status)
	}

	// Session cannot complete while Again card is still pending.
	if err := repo.CompleteReviewSession(task.ID); !errors.Is(err, db.ErrReviewSessionOpen) {
		t.Fatalf("expected ErrReviewSessionOpen, got %v", err)
	}

	// FSRS review log must still have been written for the Again rating.
	lastReviewed, err := repo.GetLastFlashcardReviewTime(cardID)
	if err != nil {
		t.Fatalf("GetLastFlashcardReviewTime failed: %v", err)
	}
	if lastReviewed == 0 {
		t.Fatalf("expected FSRS review log entry to be recorded on Again rating")
	}

	// Rating Good (3) should now mark the card reviewed and drop remaining to 0.
	remaining, err = svc.RecordCardReview(task.ID, cardID, scheduler.Good)
	if err != nil {
		t.Fatalf("RecordCardReview(Good) failed: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("expected remaining=0 after Good rating, got %d", remaining)
	}
	if err := repo.CompleteReviewSession(task.ID); err != nil {
		t.Fatalf("CompleteReviewSession failed after Good rating: %v", err)
	}
}
