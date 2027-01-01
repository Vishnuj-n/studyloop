package db

import (
	"os"
	"testing"

	"ai-tutor/internal/models"
)

func TestGamificationRepo(t *testing.T) {
	tempDB := "test_gamification_repo.db"
	_ = os.Remove(tempDB)
	defer func() { _ = os.Remove(tempDB) }()

	repo, err := Init(tempDB, "")
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	defer func() { _ = repo.Close() }()

	// 1. Get initial profile
	prof, err := repo.GetGamificationProfile()
	if err != nil {
		t.Fatalf("GetGamificationProfile failed: %v", err)
	}
	if prof.UserID != 1 || prof.TotalXP != 0 || prof.CurrentTitle != "The Apprentice I" || prof.Level != 1 || prof.StreakFreezesOwned != 1 {
		t.Fatalf("unexpected default profile: %+v", prof)
	}

	// 2. Add XP and Coins (1500 XP unlocks The Scholar I)
	updatedProf, unlockedTitle, err := repo.AddXPAndCoins(1500, 60)
	if err != nil {
		t.Fatalf("AddXPAndCoins failed: %v", err)
	}
	if updatedProf.TotalXP != 1500 || updatedProf.Coins != 60 || updatedProf.Level != 6 {
		t.Fatalf("unexpected updated values: %+v", updatedProf)
	}
	if updatedProf.CurrentTitle != "The Scholar I" {
		t.Fatalf("expected title 'The Scholar I', got %q", updatedProf.CurrentTitle)
	}
	if unlockedTitle != "The Scholar I" {
		t.Fatalf("expected unlockedTitle 'The Scholar I', got %q", unlockedTitle)
	}

	// 3. Create Pending Loot Box
	box := models.PendingLootBox{
		ID:           "box-123",
		TaskID:       "task-1",
		BoxTier:      "SILVER",
		RewardType:   "XP",
		RewardAmount: 75,
	}
	if err := repo.CreatePendingLootBox(box); err != nil {
		t.Fatalf("CreatePendingLootBox failed: %v", err)
	}

	boxes, err := repo.GetUnopenedLootBoxes()
	if err != nil {
		t.Fatalf("GetUnopenedLootBoxes failed: %v", err)
	}
	if len(boxes) != 1 || boxes[0].ID != "box-123" {
		t.Fatalf("expected 1 unopened box, got: %+v", boxes)
	}

	// 4. Claim Loot Box
	claimedBox, afterClaimProf, err := repo.ClaimLootBox("box-123")
	if err != nil {
		t.Fatalf("ClaimLootBox failed: %v", err)
	}
	if !claimedBox.Opened {
		t.Fatalf("claimed box opened flag should be true")
	}
	if afterClaimProf.TotalXP != 1500+75 {
		t.Fatalf("expected total XP %d, got %d", 1500+75, afterClaimProf.TotalXP)
	}

	// 5. Buy Streak Freeze (Cost: 150)
	// Add enough coins for testing
	_, _, err = repo.AddXPAndCoins(0, 500)
	if err != nil {
		t.Fatalf("AddXPAndCoins failed: %v", err)
	}

	nowUnix := int64(1700000000)
	afterFreezeProf, err := repo.BuyStreakFreeze(150, nowUnix)
	if err != nil {
		t.Fatalf("BuyStreakFreeze failed: %v", err)
	}
	if afterFreezeProf.Coins != 560-150 { // (60 + 500) - 150 = 410
		t.Fatalf("expected coins 410, got %d", afterFreezeProf.Coins)
	}
	if afterFreezeProf.StreakFreezesOwned != 2 { // 1 + 1 = 2
		t.Fatalf("expected 2 streak freezes, got %d", afterFreezeProf.StreakFreezesOwned)
	}

	// Max capacity test (already has 2)
	_, err = repo.BuyStreakFreeze(150, nowUnix+8*86400)
	if err != ErrFreezeInventoryFull {
		t.Fatalf("expected ErrFreezeInventoryFull, got %v", err)
	}

	// Claiming a STREAK_FREEZE loot box while at max capacity (2) converts to 100 coins and reports COINS
	coinsBeforeConvertedBox := afterFreezeProf.Coins
	freezeBox := models.PendingLootBox{
		ID:           "box-freeze-cap",
		TaskID:       "task-cap",
		BoxTier:      "GOLD",
		RewardType:   "STREAK_FREEZE",
		RewardAmount: 1,
	}
	if err := repo.CreatePendingLootBox(freezeBox); err != nil {
		t.Fatalf("CreatePendingLootBox for freeze cap failed: %v", err)
	}
	claimedFreezeBox, afterConvertedProf, err := repo.ClaimLootBox("box-freeze-cap")
	if err != nil {
		t.Fatalf("ClaimLootBox for freeze cap failed: %v", err)
	}
	if claimedFreezeBox.RewardType != "COINS" || claimedFreezeBox.RewardAmount != 100 {
		t.Fatalf("expected converted payout COINS/100, got %s/%d", claimedFreezeBox.RewardType, claimedFreezeBox.RewardAmount)
	}
	if afterConvertedProf.Coins != coinsBeforeConvertedBox+100 {
		t.Fatalf("expected coins %d after converted freeze box, got %d", coinsBeforeConvertedBox+100, afterConvertedProf.Coins)
	}
	if afterConvertedProf.StreakFreezesOwned != 2 {
		t.Fatalf("expected streak freezes to remain capped at 2, got %d", afterConvertedProf.StreakFreezesOwned)
	}

	// Consume one freeze
	consumedProf, err := repo.ConsumeStreakFreeze("2026-09-20")
	if err != nil {
		t.Fatalf("ConsumeStreakFreeze failed: %v", err)
	}
	if consumedProf.StreakFreezesOwned != 1 {
		t.Fatalf("expected 1 streak freeze owned after consumption, got %d", consumedProf.StreakFreezesOwned)
	}

	// Weekly rate limit test (buying within 7 days of last purchase)
	_, err = repo.BuyStreakFreeze(150, nowUnix+2*86400)
	if err != ErrFreezeWeeklyLimit {
		t.Fatalf("expected ErrFreezeWeeklyLimit, got %v", err)
	}

	// Successful purchase after 7 days
	afterWeeklyProf, err := repo.BuyStreakFreeze(150, nowUnix+8*86400)
	if err != nil {
		t.Fatalf("expected successful purchase after 7 days, got: %v", err)
	}
	if afterWeeklyProf.StreakFreezesOwned != 2 {
		t.Fatalf("expected 2 streak freezes after second buy, got %d", afterWeeklyProf.StreakFreezesOwned)
	}

	// 6. Test UnlockCosmetic with coins
	afterUnlockProf, err := repo.UnlockCosmetic("dark-emerald", 75)
	if err != nil {
		t.Fatalf("UnlockCosmetic failed: %v", err)
	}
	if afterUnlockProf.Coins != 410+100-150-75 { // 410 + 100 (converted freeze) - 150 - 75 = 285
		t.Fatalf("expected coins 285, got %d", afterUnlockProf.Coins)
	}

	// 6b. Test UnlockCosmetic for companion pet skin (skin:dog:husky)
	afterHuskyProf, err := repo.UnlockCosmetic("skin:dog:husky", 500)
	if err == nil {
		t.Fatalf("expected error due to insufficient coins (have 185, need 500), got nil")
	}
	_ = afterHuskyProf

	// 7. Test IncrementStat, Claimable state & manual ClaimAchievement
	if err := repo.IncrementStat("quizzes_passed", 5); err != nil {
		t.Fatalf("IncrementStat failed: %v", err)
	}

	store, err := repo.GetGamificationStore()
	if err != nil {
		t.Fatalf("GetGamificationStore failed: %v", err)
	}

	var quizMasterAch *models.Achievement
	for i := range store.Achievements {
		if store.Achievements[i].ID == "quiz_master" {
			quizMasterAch = &store.Achievements[i]
			break
		}
	}
	if quizMasterAch == nil || !quizMasterAch.Claimable {
		t.Fatalf("expected quiz_master to be Claimable, got %+v", quizMasterAch)
	}

	// Verify theme is locked until claimed
	foundMonochrome := false
	for _, th := range store.Themes {
		if th.ID == "light-monochrome" && th.Unlocked {
			foundMonochrome = true
			break
		}
	}
	if foundMonochrome {
		t.Fatalf("expected light-monochrome to remain locked before claim")
	}

	// Claim quiz_master
	storeAfterClaim, coinsEarned, unlockedItem, err := repo.ClaimAchievement("quiz_master")
	if err != nil {
		t.Fatalf("ClaimAchievement failed: %v", err)
	}
	if coinsEarned != 75 || unlockedItem != "light-monochrome" {
		t.Fatalf("expected 75 coins and light-monochrome unlocked, got coins=%d item=%s", coinsEarned, unlockedItem)
	}

	foundMonochromeAfter := false
	for _, th := range storeAfterClaim.Themes {
		if th.ID == "light-monochrome" && th.Unlocked {
			foundMonochromeAfter = true
			break
		}
	}
	if !foundMonochromeAfter {
		t.Fatalf("expected light-monochrome to be unlocked after claim")
	}
}

func TestGamificationStoreAutoReconcilesFromSQL(t *testing.T) {
	tempDB := "test_gamification_reconcile.db"
	_ = os.Remove(tempDB)
	defer func() { _ = os.Remove(tempDB) }()

	repo, err := Init(tempDB, "")
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	defer func() { _ = repo.Close() }()

	// Seed completed reading task in study_queue
	_, err = repo.db.Exec(`
		INSERT INTO notebooks (id, title, file_path) VALUES ('nb-1', 'Test NB', '/path/test.pdf');
		INSERT INTO study_queue (id, notebook_id, task_type, status) VALUES ('sq-1', 'nb-1', 'READING', 'COMPLETED');
	`)
	if err != nil {
		t.Fatalf("failed to seed reading task: %v", err)
	}

	// Seed passed quiz attempt
	_, err = repo.db.Exec(`
		INSERT INTO quiz_attempts (id, task_id, score, passed, answers_json, completed_at) VALUES ('qa-1', 'sq-1', 100, 1, '[]', 1000);
	`)
	if err != nil {
		t.Fatalf("failed to seed quiz attempt: %v", err)
	}

	store, err := repo.GetGamificationStore()
	if err != nil {
		t.Fatalf("GetGamificationStore failed: %v", err)
	}

	var firstStepAch, quizStarterAch *models.Achievement
	for i := range store.Achievements {
		if store.Achievements[i].ID == "first_step" {
			firstStepAch = &store.Achievements[i]
		}
		if store.Achievements[i].ID == "quiz_starter" {
			quizStarterAch = &store.Achievements[i]
		}
	}

	if firstStepAch == nil || firstStepAch.CurrentValue != 1 || firstStepAch.TargetValue != 1 || !firstStepAch.Claimable || firstStepAch.Title != "First Steps" {
		t.Fatalf("expected First Steps claimable (1/1), got %+v", firstStepAch)
	}
	if quizStarterAch == nil || quizStarterAch.CurrentValue != 1 || quizStarterAch.TargetValue != 1 || !quizStarterAch.Claimable || quizStarterAch.Title != "Quiz Starter" {
		t.Fatalf("expected Quiz Starter claimable (1/1), got %+v", quizStarterAch)
	}

	// Claim First Steps
	storeAfterClaim, _, _, err := repo.ClaimAchievement("first_step")
	if err != nil {
		t.Fatalf("failed to claim first_step: %v", err)
	}

	var firstStepTier2 *models.Achievement
	for i := range storeAfterClaim.Achievements {
		if storeAfterClaim.Achievements[i].ID == "first_step" {
			firstStepTier2 = &storeAfterClaim.Achievements[i]
			break
		}
	}
	if firstStepTier2 == nil || firstStepTier2.Title != "First Steps II" || firstStepTier2.TargetValue != 2 || firstStepTier2.ClaimedTier != 1 {
		t.Fatalf("expected First Steps II (1/2, claimed_tier 1), got %+v", firstStepTier2)
	}

	// Verify Tier II achievements clear RewardItem
	_ = repo.IncrementStat("reading_sessions", 5)
	_, _, _, err = repo.ClaimAchievement("night_scholar")
	if err != nil {
		t.Fatalf("failed to claim night_scholar: %v", err)
	}

	storeAfterNightClaim, err := repo.GetGamificationStore()
	if err != nil {
		t.Fatalf("GetGamificationStore after night_scholar claim failed: %v", err)
	}
	for _, a := range storeAfterNightClaim.Achievements {
		if a.ID == "night_scholar" {
			if a.Title != "Night Scholar II" {
				t.Fatalf("expected Night Scholar II, got %s", a.Title)
			}
			if a.RewardItem != "" {
				t.Fatalf("expected empty RewardItem on Night Scholar II, got %s", a.RewardItem)
			}
		}
	}
}

func TestComputeTitleInfo_MaxRank(t *testing.T) {
	// XP at max rank tier (TitleTiers[len-1].MinXP is 90000)
	currentTitle, nextTitle, nextTitleXP, currentTitleMinXP, level := ComputeTitleInfo(95000)
	if currentTitle != "The Mythic Sage II" {
		t.Errorf("expected currentTitle 'The Mythic Sage II', got %q", currentTitle)
	}
	if nextTitle != "Maximum Rank" {
		t.Errorf("expected nextTitle 'Maximum Rank', got %q", nextTitle)
	}
	if nextTitleXP != 120000 {
		t.Errorf("expected nextTitleXP 120000, got %d", nextTitleXP)
	}
	if currentTitleMinXP != 90000 {
		t.Errorf("expected currentTitleMinXP 90000, got %d", currentTitleMinXP)
	}
	if nextTitleXP <= currentTitleMinXP {
		t.Errorf("expected nextTitleXP (%d) > currentTitleMinXP (%d) to prevent division by zero", nextTitleXP, currentTitleMinXP)
	}
	if level != 100 {
		t.Errorf("expected level 100, got %d", level)
	}
}

func TestUnlockCosmetic_AlreadyUnlocked(t *testing.T) {
	tempDB := "test_cosmetic_unlocked.db"
	_ = os.Remove(tempDB)
	defer func() { _ = os.Remove(tempDB) }()

	repo, err := Init(tempDB, "")
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	defer func() { _ = repo.Close() }()

	// "dark-gruvbox" is already unlocked by default in user_gamification
	prof, err := repo.UnlockCosmetic("dark-gruvbox", 0)
	if err != nil {
		t.Fatalf("UnlockCosmetic on default unlocked cosmetic failed: %v", err)
	}
	if prof == nil {
		t.Fatalf("expected profile, got nil")
	}

	// Add coins and unlock a paid cosmetic "dark-emerald" (75 coins)
	_, _, err = repo.AddXPAndCoins(0, 200)
	if err != nil {
		t.Fatalf("AddXPAndCoins failed: %v", err)
	}

	profAfterFirstUnlock, err := repo.UnlockCosmetic("dark-emerald", 75)
	if err != nil {
		t.Fatalf("first UnlockCosmetic failed: %v", err)
	}
	coinsAfterFirst := profAfterFirstUnlock.Coins

	// Second unlock for the same item should be a no-op: coins shouldn't change
	profAfterSecondUnlock, err := repo.UnlockCosmetic("dark-emerald", 75)
	if err != nil {
		t.Fatalf("second UnlockCosmetic failed: %v", err)
	}
	if profAfterSecondUnlock.Coins != coinsAfterFirst {
		t.Errorf("coins changed on already unlocked cosmetic: had %d, now %d", coinsAfterFirst, profAfterSecondUnlock.Coins)
	}
}

