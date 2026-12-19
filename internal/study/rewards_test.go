package study

import (
	"testing"

	"ai-tutor/internal/models"
)

func TestRollTaskRewards(t *testing.T) {
	// 1. Reading (guaranteed XP/coins, 30% chest drop chance)
	xp, coins, box := RollTaskRewards(models.StudyTaskTypeReading, 0, false)
	if xp != 20 || coins != 5 {
		t.Fatalf("unexpected reading rewards: xp=%d coins=%d", xp, coins)
	}
	if box != nil && box.RewardAmount <= 0 {
		t.Fatalf("unexpected invalid chest when dropped: %+v", box)
	}

	// 2. Quiz Ace (guaranteed 100% drop with achievement odds)
	xp, coins, box = RollTaskRewards(models.StudyTaskTypeQuiz, 100, true)
	if xp != 100 || coins != 25 {
		t.Fatalf("unexpected quiz ace rewards: xp=%d coins=%d", xp, coins)
	}
	if box == nil || box.RewardAmount <= 0 {
		t.Fatalf("unexpected missing chest on quiz ace: %+v", box)
	}

	// 3. Milestone Exam (pass earns 150 XP / 35 coins + chest; fail earns nothing)
	xp, coins, box = RollTaskRewards(models.StudyTaskTypeMilestoneExam, 80, false)
	if xp != 150 || coins != 35 {
		t.Fatalf("unexpected passing milestone rewards: xp=%d coins=%d", xp, coins)
	}
	if box == nil || box.RewardAmount <= 0 {
		t.Fatalf("unexpected missing chest on passing milestone exam: %+v", box)
	}
	xp, coins, box = RollTaskRewards(models.StudyTaskTypeMilestoneExam, 0, false)
	if xp != 0 || coins != 0 || box != nil {
		t.Fatalf("expected zero rewards on failed milestone exam, got xp=%d coins=%d box=%+v", xp, coins, box)
	}

	// 4. Socratic Rescue must not out-reward passing on the first try
	rescueXP, rescueCoins, rescueBox := RollTaskRewards(models.StudyTaskTypeSocraticRemedial, 100, true)
	if rescueXP != 0 || rescueCoins != 0 || rescueBox != nil {
		t.Fatalf("expected zero rewards on socratic rescue, got xp=%d coins=%d box=%+v", rescueXP, rescueCoins, rescueBox)
	}
	firstTryPassXP, firstTryPassCoins, _ := RollTaskRewards(models.StudyTaskTypeQuiz, 75, false)
	if rescueXP+firstTryPassXP > firstTryPassXP || rescueCoins+firstTryPassCoins > firstTryPassCoins {
		t.Fatalf("expected first-try pass (%d XP/%d coins) >= fail+rescue+requiz (%d XP/%d coins)",
			firstTryPassXP, firstTryPassCoins, rescueXP+firstTryPassXP, rescueCoins+firstTryPassCoins)
	}
}
