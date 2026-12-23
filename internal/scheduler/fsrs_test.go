package scheduler

import (
	"testing"
	"time"

	"ai-tutor/internal/models"
)

func mustNextState(t *testing.T, state models.FlashcardState, rating int, now time.Time, dueAt, lastReviewedAt int64) models.FlashcardState {
	t.Helper()
	fsrsCard := FlashcardStateToCard(state, dueAt, lastReviewedAt)
	resCard, err := NextFSRSState(fsrsCard, rating, now)
	if err != nil {
		t.Fatalf("NextFSRSState failed: %v", err)
	}
	return models.CardToFlashcardState(resCard)
}

func TestNextFSRSStateFirstReviewProducesValidStateForAllRatings(t *testing.T) {
	ratings := []int{Again, Hard, Good, Easy}
	for _, rating := range ratings {
		t.Run(ratingName(rating), func(t *testing.T) {
			state := mustNextState(t, models.FlashcardState{}, rating, time.Now(), 0, 0)
			if state.Reps != 1 {
				t.Fatalf("expected reps=1, got %d", state.Reps)
			}
			if state.Difficulty <= 0 {
				t.Fatalf("expected difficulty > 0, got %f", state.Difficulty)
			}
			if state.Stability <= 0 {
				t.Fatalf("expected stability > 0, got %f", state.Stability)
			}
			if state.Lapses != 0 {
				t.Fatalf("expected lapses=0 for first review, got %d", state.Lapses)
			}
		})
	}
}

func TestNextFSRSStateRepeatedReviewsIncreaseRepsAndAgainIncrementsLapses(t *testing.T) {
	t0 := time.Now()
	state := mustNextState(t, models.FlashcardState{}, Good, t0, 0, 0)
	if state.Reps != 1 {
		t.Fatalf("expected reps after first review = 1, got %d", state.Reps)
	}

	t1 := t0.Add(24 * time.Hour)
	next := mustNextState(t, state, Good, t1, t0.Unix(), t0.Unix())
	if next.Reps != 2 {
		t.Fatalf("expected reps after second review = 2, got %d", next.Reps)
	}
	if next.ScheduledDays <= 0 {
		t.Fatalf("expected positive scheduled_days after repeated good review, got %d", next.ScheduledDays)
	}

	t2 := t1.Add(24 * time.Hour)
	lapsed := mustNextState(t, next, Again, t2, t1.Unix(), t1.Unix())
	if lapsed.Reps != 3 {
		t.Fatalf("expected reps after again = 3, got %d", lapsed.Reps)
	}
	if lapsed.Lapses != 1 {
		t.Fatalf("expected lapses=1 after again, got %d", lapsed.Lapses)
	}
}

func ratingName(rating int) string {
	switch rating {
	case Again:
		return "again"
	case Hard:
		return "hard"
	case Good:
		return "good"
	case Easy:
		return "easy"
	default:
		return "unknown"
	}
}

func TestFormatIntervalShowsActualMinutes(t *testing.T) {
	cases := []struct {
		diff          time.Duration
		scheduledDays uint64
		want          string
	}{
		{0, 0, "<1m"},
		{20 * time.Second, 0, "<1m"},
		{1 * time.Minute, 0, "1m"},
		{5*time.Minute + 30*time.Second, 0, "6m"},
		{10 * time.Minute, 0, "10m"},
		{45 * time.Minute, 0, "45m"},
		{2 * time.Hour, 0, "2h"},
		{24 * time.Hour, 1, "1d"},
		{3 * 24 * time.Hour, 3, "3d"},
	}
	for _, tc := range cases {
		if got := formatInterval(tc.diff, tc.scheduledDays); got != tc.want {
			t.Errorf("formatInterval(%v, %d) = %q, want %q", tc.diff, tc.scheduledDays, got, tc.want)
		}
	}
}

func TestCalculateNextIntervalsNewCardShowsActualAgainInterval(t *testing.T) {
	now := time.Now()
	card := FlashcardStateToCard(models.FlashcardState{}, 0, 0)
	intervals := CalculateNextIntervals(card, now)
	if intervals.Again != "1m" {
		t.Fatalf("expected Again interval for new card to be 1m, got %q", intervals.Again)
	}
	if intervals.Hard == "" || intervals.Hard == "<10m" {
		t.Fatalf("expected Hard interval to show actual value, got %q", intervals.Hard)
	}
	if intervals.Good != "10m" {
		t.Fatalf("expected Good interval for new card to be 10m, got %q", intervals.Good)
	}
	if intervals.Easy == "" {
		t.Fatalf("expected non-empty Easy interval")
	}
}
