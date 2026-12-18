package db

import (
	"database/sql"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"ai-tutor/internal/embeddings"
	"ai-tutor/internal/models"
)

func TestIngestNotebookContentByTopicRollsBackOnMidTransactionFailure(t *testing.T) {
	initDBForTest(t, false, 0)

	notebookID := "nb-rollback"
	if err := testRepo.EnsureTopic("os-scheduling", "OS Scheduling"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := testRepo.CreateNotebook(notebookID, "Rollback Notebook", "/tmp/rollback.txt", "txt", "os-scheduling", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := testRepo.UpdateNotebookStatus(notebookID, "uploaded_unlinked"); err != nil {
		t.Fatalf("UpdateNotebookStatus failed: %v", err)
	}
	if err := testRepo.UpdateNotebookChunkCount(notebookID, 7); err != nil {
		t.Fatalf("UpdateNotebookChunkCount failed: %v", err)
	}

	groups := []NotebookTopicIngestionGroup{
		{
			TopicID: "os-scheduling",
			Chunks: []NotebookChunkInput{
				{ID: "nbc_nb-rollback_1_1", Text: "valid chunk", TokenCount: 2, PageNum: 1},
			},
		},
		{
			TopicID: "",
			Chunks:  []NotebookChunkInput{},
		},
	}

	err := testRepo.IngestNotebookContentByTopic(notebookID, groups)
	if err == nil {
		t.Fatalf("expected ingestion to fail for empty topic id")
	}

	assertCountEquals(t, `SELECT COUNT(*) FROM chunks WHERE id LIKE ?`, "nbc_nb-rollback_%", 0)
	assertCountEquals(t, `SELECT COUNT(*) FROM notebook_chunks WHERE notebook_id = ?`, notebookID, 0)

	var status string
	var chunkCount int
	if err := testRepo.db.QueryRow(`SELECT status, chunk_count FROM notebooks WHERE id = ?`, notebookID).Scan(&status, &chunkCount); err != nil {
		t.Fatalf("failed to read notebook state: %v", err)
	}
	if status != "uploaded_unlinked" {
		t.Fatalf("expected notebook status rollback to uploaded_unlinked, got %q", status)
	}
	if chunkCount != 7 {
		t.Fatalf("expected notebook chunk_count rollback to 7, got %d", chunkCount)
	}
}

func TestDeleteNotebookRemovesLinkedDataAndPreservesUnrelatedRows(t *testing.T) {
	initDBForTest(t, true, 3)

	notebookID := "nb-delete"
	keepNotebookID := "nb-keep"
	autoTopicID := "nb-" + notebookID + "-topic-a"
	keepTopicID := "topic-keep"

	seedTestNotebookWithTopic(t, notebookID, autoTopicID, "", 1, 1)
	seedTestNotebookWithTopic(t, keepNotebookID, keepTopicID, "", 1, 1)
	if _, err := testRepo.db.Exec(`INSERT INTO topic_progress (topic_id, mastery_score) VALUES (?, 0.1)`, autoTopicID); err != nil {
		t.Fatalf("failed to insert topic_progress: %v", err)
	}

	chunkDelID := "chunk-del"
	if err := testRepo.CreateChunk(chunkDelID, autoTopicID, "delete chunk body", 3, 1); err != nil {
		t.Fatalf("CreateChunk delete failed: %v", err)
	}
	if err := testRepo.LinkChunksToNotebook(notebookID, []string{chunkDelID}); err != nil {
		t.Fatalf("LinkChunksToNotebook delete failed: %v", err)
	}

	chunkKeepID := "chunk-keep"
	if err := testRepo.CreateChunk(chunkKeepID, keepTopicID, "keep chunk body", 3, 1); err != nil {
		t.Fatalf("CreateChunk keep failed: %v", err)
	}
	if err := testRepo.LinkChunksToNotebook(keepNotebookID, []string{chunkKeepID}); err != nil {
		t.Fatalf("LinkChunksToNotebook keep failed: %v", err)
	}

	if err := testRepo.UpsertChunkVector(chunkDelID, []float32{1, 0, 0}); err != nil {
		t.Fatalf("UpsertChunkVector delete failed: %v", err)
	}
	if err := testRepo.UpsertChunkVector(chunkKeepID, []float32{0, 1, 0}); err != nil {
		t.Fatalf("UpsertChunkVector keep failed: %v", err)
	}

	if err := testRepo.DeleteNotebook(notebookID); err != nil {
		t.Fatalf("DeleteNotebook failed: %v", err)
	}

	assertCountEquals(t, `SELECT COUNT(*) FROM notebooks WHERE id = ?`, notebookID, 0)
	assertCountEquals(t, `SELECT COUNT(*) FROM notebook_chunks WHERE notebook_id = ?`, notebookID, 0)
	assertCountEquals(t, `SELECT COUNT(*) FROM chunks WHERE id = ?`, chunkDelID, 0)
	assertCountEquals(t, `SELECT COUNT(*) FROM topic_progress WHERE topic_id = ?`, autoTopicID, 0)
	assertCountEquals(t, `SELECT COUNT(*) FROM topics WHERE id = ?`, autoTopicID, 0)
	assertCountEquals(t, `SELECT COUNT(*) FROM chunk_vectors cv JOIN chunks c ON c.rowid = cv.rowid WHERE c.id = ?`, chunkDelID, 0)

	assertCountEquals(t, `SELECT COUNT(*) FROM notebooks WHERE id = ?`, keepNotebookID, 1)
	assertCountEquals(t, `SELECT COUNT(*) FROM chunks WHERE id = ?`, chunkKeepID, 1)
	assertCountEquals(t, `SELECT COUNT(*) FROM topics WHERE id = ?`, keepTopicID, 1)
	assertCountEquals(t, `SELECT COUNT(*) FROM chunk_vectors cv JOIN chunks c ON c.rowid = cv.rowid WHERE c.id = ?`, chunkKeepID, 1)
}

func TestDeleteNotebookPreservesSharedTopicData(t *testing.T) {
	initDBForTest(t, true, 3)

	nb1 := "nb-shared-1"
	nb2 := "nb-shared-2"
	sharedTopicID := "topic-shared-common"

	seedTestNotebookWithTopic(t, nb1, sharedTopicID, "", 1, 1)
	seedTestNotebookWithTopic(t, nb2, sharedTopicID, "", 1, 1)

	// Insert cards, review logs, and progress for the shared topic
	cardID := "card-shared-1"
	if _, err := testRepo.db.Exec(`INSERT INTO fsrs_cards (id, topic_id, prompt, answer) VALUES (?, ?, 'Prompt 1', 'Answer 1')`, cardID, sharedTopicID); err != nil {
		t.Fatalf("failed to insert fsrs_cards: %v", err)
	}
	if _, err := testRepo.db.Exec(`INSERT INTO fsrs_review_log (id, topic_id, activity_type, reference_id, rating, reviewed_at, scheduled_days, state_before_json, state_after_json) VALUES ('log-1', ?, 'flashcard', ?, 3, 1000, 1, '{}', '{}')`, sharedTopicID, cardID); err != nil {
		t.Fatalf("failed to insert fsrs_review_log: %v", err)
	}
	if _, err := testRepo.db.Exec(`INSERT INTO topic_progress (topic_id, mastery_score) VALUES (?, 0.75)`, sharedTopicID); err != nil {
		t.Fatalf("failed to insert topic_progress: %v", err)
	}

	// Delete notebook 1
	if err := testRepo.DeleteNotebook(nb1); err != nil {
		t.Fatalf("DeleteNotebook nb1 failed: %v", err)
	}

	// nb1 should be deleted, but shared topic and its data must remain intact because nb2 still links to it
	assertCountEquals(t, `SELECT COUNT(*) FROM notebooks WHERE id = ?`, nb1, 0)
	assertCountEquals(t, `SELECT COUNT(*) FROM notebooks WHERE id = ?`, nb2, 1)
	assertCountEquals(t, `SELECT COUNT(*) FROM topics WHERE id = ?`, sharedTopicID, 1)
	assertCountEquals(t, `SELECT COUNT(*) FROM fsrs_cards WHERE id = ?`, cardID, 1)
	assertCountEquals(t, `SELECT COUNT(*) FROM fsrs_review_log WHERE id = 'log-1'`, "", 1)
	assertCountEquals(t, `SELECT COUNT(*) FROM topic_progress WHERE topic_id = ?`, sharedTopicID, 1)
	assertCountEquals(t, `SELECT COUNT(*) FROM notebook_topics WHERE notebook_id = ?`, nb2, 1)

	// Now delete notebook 2 - since no other notebooks link to it, topic data should be cascade cleaned
	if err := testRepo.DeleteNotebook(nb2); err != nil {
		t.Fatalf("DeleteNotebook nb2 failed: %v", err)
	}
	assertCountEquals(t, `SELECT COUNT(*) FROM notebooks WHERE id = ?`, nb2, 0)
	assertCountEquals(t, `SELECT COUNT(*) FROM fsrs_cards WHERE id = ?`, cardID, 0)
	assertCountEquals(t, `SELECT COUNT(*) FROM fsrs_review_log WHERE id = 'log-1'`, "", 0)
	assertCountEquals(t, `SELECT COUNT(*) FROM topic_progress WHERE topic_id = ?`, sharedTopicID, 0)
	assertCountEquals(t, `SELECT COUNT(*) FROM topics WHERE id = ?`, sharedTopicID, 0)
}

func TestSearchVectorsForTopicScopesResultsByTopicID(t *testing.T) {
	initDBForTest(t, true, 3)
	if !distanceFunctionAvailable(t) {
		t.Skip("sqlite-vec vec_distance_cosine() function is unavailable in this runtime")
	}

	topicA := "topic-scope-a"
	topicB := "topic-scope-b"
	if err := testRepo.EnsureTopic(topicA, "Topic A"); err != nil {
		t.Fatalf("EnsureTopic topicA failed: %v", err)
	}
	if err := testRepo.EnsureTopic(topicB, "Topic B"); err != nil {
		t.Fatalf("EnsureTopic topicB failed: %v", err)
	}

	chunkA := "chunk-scope-a"
	if err := testRepo.CreateChunk(chunkA, topicA, "topic a chunk", 3, 1); err != nil {
		t.Fatalf("CreateChunk topicA failed: %v", err)
	}

	chunkB := "chunk-scope-b"
	if err := testRepo.CreateChunk(chunkB, topicB, "topic b chunk", 3, 2); err != nil {
		t.Fatalf("CreateChunk topicB failed: %v", err)
	}

	// Topic B is globally closer to the query, but scoped search for topic A must never return it.
	if err := testRepo.UpsertChunkVector(chunkA, []float32{0, 1, 0}); err != nil {
		t.Fatalf("UpsertChunkVector chunkA failed: %v", err)
	}
	if err := testRepo.UpsertChunkVector(chunkB, []float32{1, 0, 0}); err != nil {
		t.Fatalf("UpsertChunkVector chunkB failed: %v", err)
	}

	query := []float32{1, 0, 0}
	gotA, err := testRepo.SearchVectorsForTopic(topicA, query, 5, 0, 0)
	if err != nil {
		t.Fatalf("SearchVectorsForTopic topicA failed: %v", err)
	}
	if len(gotA) == 0 {
		t.Fatalf("expected at least one scoped result for topicA")
	}
	if contains(gotA, chunkB) {
		t.Fatalf("scoped results leaked chunk from another topic: %#v", gotA)
	}
	if !contains(gotA, chunkA) {
		t.Fatalf("expected scoped results to contain chunkA, got %#v", gotA)
	}

	gotB, err := testRepo.SearchVectorsForTopic(topicB, query, 5, 0, 0)
	if err != nil {
		t.Fatalf("SearchVectorsForTopic topicB failed: %v", err)
	}
	if len(gotB) == 0 || gotB[0] != chunkB {
		t.Fatalf("expected topicB to return its own chunk first, got %#v", gotB)
	}
}

func TestGetNotebookTopicTreeDeduplicatesTopicRowsPerNotebook(t *testing.T) {
	initDBForTest(t, false, 0)

	notebookID := "nb-tree-dedupe"
	topicID := "topic-tree-dedupe"
	if err := testRepo.CreateNotebook(notebookID, "Dedupe Notebook", "/tmp/dedupe.txt", "txt", "", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := testRepo.EnsureTopic(topicID, "Shared Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}

	chunkA := "chunk-tree-dedupe-a"
	chunkB := "chunk-tree-dedupe-b"
	if err := testRepo.CreateChunk(chunkA, topicID, "chunk a", 2, 1); err != nil {
		t.Fatalf("CreateChunk chunkA failed: %v", err)
	}
	if err := testRepo.CreateChunk(chunkB, topicID, "chunk b", 2, 2); err != nil {
		t.Fatalf("CreateChunk chunkB failed: %v", err)
	}

	if err := testRepo.LinkChunksToNotebook(notebookID, []string{chunkA, chunkB}); err != nil {
		t.Fatalf("LinkChunksToNotebook failed: %v", err)
	}

	tree, err := testRepo.GetNotebookTopicTree(nil)
	if err != nil {
		t.Fatalf("GetNotebookTopicTree failed: %v", err)
	}
	if len(tree) != 1 {
		t.Fatalf("expected 1 notebook, got %#v", tree)
	}
}

func TestCreateChunkPopulatesHash(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "topic-hash-test"
	if err := testRepo.EnsureTopic(topicID, "Hash Test Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}

	chunkID := "chunk-hash-1"
	chunkText := "testing lsm chunk hash deduplication"
	if err := testRepo.CreateChunk(chunkID, topicID, chunkText, 5, 1); err != nil {
		t.Fatalf("CreateChunk failed: %v", err)
	}

	chunks, err := testRepo.GetChunksForTopic(topicID)
	if err != nil {
		t.Fatalf("GetChunksForTopic failed: %v", err)
	}
	if len(chunks) == 0 {
		t.Fatalf("expected at least 1 chunk")
	}

	var foundHash string
	err = testRepo.db.QueryRow("SELECT chunk_hash FROM chunks WHERE id = ?", chunkID).Scan(&foundHash)
	if err != nil {
		t.Fatalf("failed to query chunk_hash: %v", err)
	}
	if foundHash == "" {
		t.Fatalf("expected non-empty chunk_hash for inserted chunk")
	}
}

func TestSearchVectorsForTopicFiltersByPageWindow(t *testing.T) {
	initDBForTest(t, true, 3)

	if !distanceFunctionAvailable(t) {
		t.Skip("sqlite-vec vec_distance_cosine() function is unavailable in this runtime")
	}

	topicA := "topic-window-a"
	topicB := "topic-window-b"
	if err := testRepo.EnsureTopic(topicA, "Topic A"); err != nil {
		t.Fatalf("EnsureTopic topicA failed: %v", err)
	}
	if err := testRepo.EnsureTopic(topicB, "Topic B"); err != nil {
		t.Fatalf("EnsureTopic topicB failed: %v", err)
	}

	chunkA := "chunk-window-a"
	if err := testRepo.CreateChunk(chunkA, topicA, "topic a chunk", 1, 3); err != nil {
		t.Fatalf("CreateChunk chunkA failed: %v", err)
	}

	chunkB := "chunk-window-b"
	if err := testRepo.CreateChunk(chunkB, topicB, "topic b chunk", 2, 8); err != nil {
		t.Fatalf("CreateChunk chunkB failed: %v", err)
	}

	if err := testRepo.UpsertChunkVector(chunkA, []float32{1, 0, 0}); err != nil {
		t.Fatalf("UpsertChunkVector chunkA failed: %v", err)
	}
	if err := testRepo.UpsertChunkVector(chunkB, []float32{1, 0, 0}); err != nil {
		t.Fatalf("UpsertChunkVector chunkB failed: %v", err)
	}

	query := []float32{1, 0, 0}

	gotAIn, err := testRepo.SearchVectorsForTopic(topicA, query, 5, 2, 4)
	if err != nil {
		t.Fatalf("SearchVectorsForTopic topicA in-range failed: %v", err)
	}
	if !contains(gotAIn, chunkA) {
		t.Fatalf("expected in-range results to contain chunkA, got %#v", gotAIn)
	}
	if contains(gotAIn, chunkB) {
		t.Fatalf("expected in-range results to exclude chunkB, got %#v", gotAIn)
	}

	gotAOut, err := testRepo.SearchVectorsForTopic(topicA, query, 5, 7, 9)
	if err != nil {
		t.Fatalf("SearchVectorsForTopic topicA out-of-range failed: %v", err)
	}
	if contains(gotAOut, chunkA) {
		t.Fatalf("expected out-of-range results to exclude chunkA, got %#v", gotAOut)
	}

	gotBIn, err := testRepo.SearchVectorsForTopic(topicB, query, 5, 7, 9)
	if err != nil {
		t.Fatalf("SearchVectorsForTopic topicB in-range failed: %v", err)
	}
	if !contains(gotBIn, chunkB) {
		t.Fatalf("expected in-range results to contain chunkB, got %#v", gotBIn)
	}
}

func TestGetNotebookTopicTreeIncludesTopiclessAndIgnoresBrokenLinks(t *testing.T) {
	initDBForTest(t, false, 0)

	notebookID := "nb-tree-empty"
	if err := testRepo.CreateNotebook(notebookID, "Empty Notebook", "/tmp/empty.txt", "txt", "", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	if _, err := testRepo.db.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatalf("failed to disable foreign keys: %v", err)
	}
	t.Cleanup(func() {
		if _, err := testRepo.db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
			t.Fatalf("failed to re-enable foreign keys: %v", err)
		}
	})

	if _, err := testRepo.db.Exec(`
		INSERT INTO notebook_chunks (id, notebook_id, chunk_id, page_num)
		VALUES (?, ?, ?, ?)
	`, "broken-link", notebookID, "missing-chunk", 1); err != nil {
		t.Fatalf("failed to insert broken notebook chunk link: %v", err)
	}

	tree, err := testRepo.GetNotebookTopicTree(nil)
	if err != nil {
		t.Fatalf("GetNotebookTopicTree failed: %v", err)
	}
	if len(tree) != 1 {
		t.Fatalf("expected 1 notebook, got %#v", tree)
	}
	if tree[0].NotebookID != notebookID {
		t.Fatalf("unexpected notebook entry: %#v", tree[0])
	}
	if len(tree[0].Topics) != 0 {
		t.Fatalf("expected empty topics for topicless/broken notebook, got %#v", tree[0].Topics)
	}
}

func distanceFunctionAvailable(t *testing.T) bool {
	t.Helper()

	var distance float64
	err := testRepo.db.QueryRow(`SELECT vec_distance_cosine(?, ?)`, "[1,0,0]", "[1,0,0]").Scan(&distance)
	if err != nil {
		return false
	}
	// Identical vectors should yield ~0 distance
	return distance < 1e-9 && distance > -1e-9
}

func TestIngestNotebookContentByTopicRejectsWhitespaceOnlyIDs(t *testing.T) {
	initDBForTest(t, false, 0)

	notebookID := "nb-whitespace-test"
	if err := testRepo.CreateNotebook(notebookID, "Whitespace Test Notebook", "/tmp/ws.txt", "txt", "", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	// Test 1: Whitespace-only notebookID should be rejected
	groups := []NotebookTopicIngestionGroup{
		{
			TopicID: "valid-topic",
			Chunks:  []NotebookChunkInput{},
		},
	}

	err := testRepo.IngestNotebookContentByTopic("   ", groups)
	if err == nil {
		t.Fatal("expected IngestNotebookContentByTopic to reject whitespace-only notebookID")
	}
	if !strings.Contains(err.Error(), "notebook id is required") {
		t.Fatalf("unexpected error message: %v", err)
	}

	// Test 2: Whitespace-only TopicID should be rejected
	groups2 := []NotebookTopicIngestionGroup{
		{
			TopicID: "   ",
			Chunks:  []NotebookChunkInput{},
		},
	}

	err = testRepo.IngestNotebookContentByTopic(notebookID, groups2)
	if err == nil {
		t.Fatal("expected IngestNotebookContentByTopic to reject whitespace-only TopicID")
	}
	if !strings.Contains(err.Error(), "topic id is required") {
		t.Fatalf("unexpected error message: %v", err)
	}

	// Test 3: Leading/trailing whitespace should be trimmed for valid IDs
	validGroups := []NotebookTopicIngestionGroup{
		{
			TopicID: "  valid-topic-ws  ",
			Chunks: []NotebookChunkInput{
				{ID: "c-ws-1", Text: "chunk text", TokenCount: 2, PageNum: 1},
			},
		},
	}

	if err := testRepo.EnsureTopic("valid-topic-ws", "Valid Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}

	// This should succeed - whitespace should be trimmed from TopicID
	err = testRepo.IngestNotebookContentByTopic("  "+notebookID+"  ", validGroups)
	if err != nil {
		t.Fatalf("IngestNotebookContentByTopic with trimmed IDs failed: %v", err)
	}

	// Verify that the topic without whitespace was used (not with whitespace)
	assertCountEquals(t, `SELECT COUNT(*) FROM chunks WHERE id = ?`, "c-ws-1", 1)

	var chunkTopicID string
	if err := testRepo.db.QueryRow(`SELECT topic_id FROM chunks WHERE id = ?`, "c-ws-1").Scan(&chunkTopicID); err != nil {
		t.Fatalf("failed to query chunk topic_id: %v", err)
	}
	if chunkTopicID != "valid-topic-ws" {
		t.Fatalf("expected chunk topic_id to be trimmed 'valid-topic-ws', got %q", chunkTopicID)
	}
}

func TestGetChunkTextsForTopicPageRangeIncludesBufferPage(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "completion-context-topic"
	notebookID := "completion-context-notebook"
	if err := testRepo.EnsureTopic(topicID, "Completion Context"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := testRepo.CreateNotebook(notebookID, "Completion Context", "/tmp/context.txt", "txt", "", "", 4, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	groups := []NotebookTopicIngestionGroup{{
		TopicID: topicID,
		Chunks: []NotebookChunkInput{
			{ID: "completion-context-c1", Text: "page one", TokenCount: 2, PageNum: 1},
			{ID: "completion-context-c2", Text: "page two", TokenCount: 2, PageNum: 2},
			{ID: "completion-context-c3", Text: "page three buffer", TokenCount: 3, PageNum: 3},
			{ID: "completion-context-c4", Text: "page four", TokenCount: 2, PageNum: 4},
		},
	}}
	if err := testRepo.IngestNotebookContentByTopic(notebookID, groups); err != nil {
		t.Fatalf("IngestNotebookContentByTopic failed: %v", err)
	}

	texts, err := testRepo.GetChunkTextsForTopicPageRange(topicID, 1, 3)
	if err != nil {
		t.Fatalf("GetChunkTextsForTopicPageRange failed: %v", err)
	}
	want := []string{"page one", "page two", "page three buffer"}
	if !equalStringSlices(texts, want) {
		t.Fatalf("unexpected context texts: got=%#v want=%#v", texts, want)
	}
}

func TestUpdateTopicReadingCursorMarksLearnedAtEnd(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "cursor-topic"
	if err := testRepo.EnsureTopic(topicID, "Cursor Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := testRepo.UpdateTopicPageBounds(topicID, 1, 4); err != nil {
		t.Fatalf("UpdateTopicPageBounds failed: %v", err)
	}

	if err := testRepo.UpdateTopicReadingCursor(topicID, 3, false); err != nil {
		t.Fatalf("UpdateTopicReadingCursor reading failed: %v", err)
	}
	var cursor int
	var status string
	if err := testRepo.db.QueryRow(`SELECT current_page_cursor, status FROM topics WHERE id = ?`, topicID).Scan(&cursor, &status); err != nil {
		t.Fatalf("failed to read topic cursor: %v", err)
	}
	if cursor != 3 || status != "reading" {
		t.Fatalf("unexpected reading cursor/status: cursor=%d status=%s", cursor, status)
	}

	if err := testRepo.UpdateTopicReadingCursor(topicID, 5, true); err != nil {
		t.Fatalf("UpdateTopicReadingCursor learned failed: %v", err)
	}
	if err := testRepo.db.QueryRow(`SELECT current_page_cursor, status FROM topics WHERE id = ?`, topicID).Scan(&cursor, &status); err != nil {
		t.Fatalf("failed to read learned cursor: %v", err)
	}
	if cursor != 5 || status != "learned" {
		t.Fatalf("unexpected learned cursor/status: cursor=%d status=%s", cursor, status)
	}
}

func TestContextLockedVectorRetrievalP95Under50ms(t *testing.T) {
	initDBForTest(t, true, 3)
	if !distanceFunctionAvailable(t) {
		t.Skip("sqlite-vec vec_distance_cosine() function is unavailable in this runtime")
	}

	topicID := "perf-vector-topic"
	if err := testRepo.EnsureTopic(topicID, "Perf Vector Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	for i := 1; i <= 120; i++ {
		chunkID := fmt.Sprintf("perf-vector-c%03d", i)
		if err := insertChunkRow(testRepo.db, topicID, NotebookChunkInput{
			ID: chunkID, Text: fmt.Sprintf("chunk %d", i), TokenCount: 2, PageNum: (i % 12) + 1,
		}); err != nil {
			t.Fatalf("insertChunkRow failed: %v", err)
		}
		if err := testRepo.UpsertChunkVector(chunkID, []float32{float32(i % 3), float32((i + 1) % 3), 1}); err != nil {
			t.Fatalf("UpsertChunkVector failed: %v", err)
		}
	}

	durations := make([]time.Duration, 0, 160)
	query := []float32{1, 0, 1}
	for i := 0; i < 160; i++ {
		started := time.Now()
		if _, err := testRepo.SearchVectorsForTopic(topicID, query, 5, 3, 8); err != nil {
			t.Fatalf("SearchVectorsForTopic failed: %v", err)
		}
		durations = append(durations, time.Since(started))
	}

	// Skip test when PERF_RUN is not set, evaluate performance when it is set
	if os.Getenv("PERF_RUN") == "" {
		t.Skip("performance test disabled - run with PERF_RUN=1 to enable")
	}

	if p95Duration(durations) >= 50*time.Millisecond {
		t.Fatalf("context-locked vector retrieval p95: %s exceeds threshold: 50ms", p95Duration(durations))
	}
}

func p95Duration(durations []time.Duration) time.Duration {
	if len(durations) == 0 {
		return 0
	}
	sorted := append([]time.Duration(nil), durations...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	idx := int(float64(len(sorted))*0.95) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func TestInsertFSRSReviewLogSuccessfulInsertion(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "test-fsrs-topic"
	if err := testRepo.EnsureTopic(topicID, "FSRS Test Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}

	reviewLog := models.FSRSReviewLog{
		ID:              "log-success",
		TopicID:         topicID,
		ActivityType:    "flashcard",
		ReferenceID:     "card-123",
		ReviewedAt:      1234567890,
		Rating:          3,
		ScheduledDays:   7,
		StateBeforeJSON: `{"reps":0,"stability":1.0}`,
		StateAfterJSON:  `{"reps":1,"stability":2.5}`,
	}

	if err := testRepo.InsertFSRSReviewLog(reviewLog); err != nil {
		t.Fatalf("InsertFSRSReviewLog failed: %v", err)
	}

	// Verify log was persisted
	var id, activity, ref, before, after string
	var reviewed, rating, scheduled int64
	if err := testRepo.db.QueryRow(`
		SELECT id, activity_type, reference_id, reviewed_at, rating, scheduled_days,
		       state_before_json, state_after_json
		FROM fsrs_review_log
		WHERE id = ?
	`, "log-success").Scan(&id, &activity, &ref, &reviewed, &rating, &scheduled, &before, &after); err != nil {
		t.Fatalf("failed to query inserted log: %v", err)
	}

	if id != "log-success" || activity != "flashcard" || ref != "card-123" {
		t.Fatalf("unexpected log data: id=%s activity=%s ref=%s", id, activity, ref)
	}
	if reviewed != 1234567890 || rating != 3 || scheduled != 7 {
		t.Fatalf("unexpected log values: reviewed=%d rating=%d scheduled=%d", reviewed, rating, scheduled)
	}
	if before != `{"reps":0,"stability":1.0}` || after != `{"reps":1,"stability":2.5}` {
		t.Fatalf("unexpected state JSON: before=%s after=%s", before, after)
	}

	assertCountEquals(t, `SELECT COUNT(*) FROM fsrs_review_log WHERE topic_id = ?`, topicID, 1)
}

func TestInsertFSRSReviewLogRejectsMissingTopic(t *testing.T) {
	initDBForTest(t, false, 0)

	reviewLog := models.FSRSReviewLog{
		ID:              "log-bad-topic",
		TopicID:         "nonexistent-topic",
		ActivityType:    "flashcard",
		ReferenceID:     "card-456",
		ReviewedAt:      1234567890,
		Rating:          2,
		ScheduledDays:   3,
		StateBeforeJSON: `{}`,
		StateAfterJSON:  `{}`,
	}

	err := testRepo.InsertFSRSReviewLog(reviewLog)
	if err == nil {
		t.Fatalf("expected error for missing topic, got success")
	}
	if !strings.Contains(err.Error(), "topic not found") {
		t.Fatalf("expected 'topic not found' error, got: %v", err)
	}

	assertCountEquals(t, `SELECT COUNT(*) FROM fsrs_review_log WHERE id = ?`, "log-bad-topic", 0)
}

func TestInsertFSRSReviewLogRejectsInvalidRating(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "test-rating-topic"
	if err := testRepo.EnsureTopic(topicID, "Rating Test Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}

	tests := []struct {
		name   string
		rating int
	}{
		{"rating_zero", 0},
		{"rating_negative", -1},
		{"rating_five", 5},
		{"rating_large", 100},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reviewLog := models.FSRSReviewLog{
				ID:              "log-" + tt.name,
				TopicID:         topicID,
				ActivityType:    "flashcard",
				ReferenceID:     "card-" + tt.name,
				ReviewedAt:      1234567890,
				Rating:          tt.rating,
				ScheduledDays:   1,
				StateBeforeJSON: `{}`,
				StateAfterJSON:  `{}`,
			}

			err := testRepo.InsertFSRSReviewLog(reviewLog)
			if err == nil {
				t.Fatalf("expected error for rating %d, got success", tt.rating)
			}
			if !strings.Contains(err.Error(), "rating must be between 1 and 4") {
				t.Fatalf("expected rating validation error, got: %v", err)
			}

			assertCountEquals(t, `SELECT COUNT(*) FROM fsrs_review_log WHERE id = ?`, "log-"+tt.name, 0)
		})
	}
}

func TestInsertFSRSReviewLogRejectsEmptyID(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "test-empty-id-topic"
	if err := testRepo.EnsureTopic(topicID, "Empty ID Test Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}

	reviewLog := models.FSRSReviewLog{
		ID:              "",
		TopicID:         topicID,
		ActivityType:    "flashcard",
		ReferenceID:     "card-789",
		ReviewedAt:      1234567890,
		Rating:          1,
		ScheduledDays:   1,
		StateBeforeJSON: `{}`,
		StateAfterJSON:  `{}`,
	}

	err := testRepo.InsertFSRSReviewLog(reviewLog)
	if err == nil {
		t.Fatalf("expected error for empty ID, got success")
	}
	if !strings.Contains(err.Error(), "review log id is required") {
		t.Fatalf("expected 'review log id is required' error, got: %v", err)
	}
}

func TestInsertFSRSReviewLogRejectsEmptyActivityType(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "test-activity-topic"
	if err := testRepo.EnsureTopic(topicID, "Activity Test Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}

	reviewLog := models.FSRSReviewLog{
		ID:              "log-activity",
		TopicID:         topicID,
		ActivityType:    "",
		ReferenceID:     "card-999",
		ReviewedAt:      1234567890,
		Rating:          1,
		ScheduledDays:   1,
		StateBeforeJSON: `{}`,
		StateAfterJSON:  `{}`,
	}

	err := testRepo.InsertFSRSReviewLog(reviewLog)
	if err == nil {
		t.Fatalf("expected error for empty activity type, got success")
	}
	if !strings.Contains(err.Error(), "activity type is required") {
		t.Fatalf("expected 'activity type is required' error, got: %v", err)
	}
}

func TestInsertFSRSReviewLogRejectsEmptyReferenceID(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "test-ref-id-topic"
	if err := testRepo.EnsureTopic(topicID, "Ref ID Test Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}

	reviewLog := models.FSRSReviewLog{
		ID:              "log-ref",
		TopicID:         topicID,
		ActivityType:    "flashcard",
		ReferenceID:     "",
		ReviewedAt:      1234567890,
		Rating:          1,
		ScheduledDays:   1,
		StateBeforeJSON: `{}`,
		StateAfterJSON:  `{}`,
	}

	err := testRepo.InsertFSRSReviewLog(reviewLog)
	if err == nil {
		t.Fatalf("expected error for empty reference id, got success")
	}
	if !strings.Contains(err.Error(), "reference id is required") {
		t.Fatalf("expected 'reference id is required' error, got: %v", err)
	}
}

func TestInsertFSRSReviewLogRejectsInvalidReviewedAt(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "test-reviewed-at-topic"
	if err := testRepo.EnsureTopic(topicID, "Reviewed At Test Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}

	tests := []struct {
		name       string
		reviewedAt int64
	}{
		{"zero", 0},
		{"negative", -1000},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reviewLog := models.FSRSReviewLog{
				ID:              "log-" + tt.name,
				TopicID:         topicID,
				ActivityType:    "flashcard",
				ReferenceID:     "card-" + tt.name,
				ReviewedAt:      tt.reviewedAt,
				Rating:          1,
				ScheduledDays:   1,
				StateBeforeJSON: `{}`,
				StateAfterJSON:  `{}`,
			}

			err := testRepo.InsertFSRSReviewLog(reviewLog)
			if err == nil {
				t.Fatalf("expected error for reviewed_at=%d, got success", tt.reviewedAt)
			}
			if !strings.Contains(err.Error(), "reviewed at is required") {
				t.Fatalf("expected reviewed at validation error, got: %v", err)
			}

			assertCountEquals(t, `SELECT COUNT(*) FROM fsrs_review_log WHERE id = ?`, "log-"+tt.name, 0)
		})
	}
}

func TestInsertFSRSReviewLogRejectsEmptyStateJSON(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "test-json-topic"
	if err := testRepo.EnsureTopic(topicID, "JSON Test Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}

	tests := []struct {
		name              string
		stateBeforeJSON   string
		stateAfterJSON    string
		shouldFail        bool
		expectedErrorPart string
	}{
		{"both_empty", "", "", true, "review state json values are required"},
		{"before_empty", "", `{}`, true, "review state json values are required"},
		{"after_empty", `{}`, "", true, "review state json values are required"},
		{"both_valid", `{"x":1}`, `{"x":2}`, false, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reviewLog := models.FSRSReviewLog{
				ID:              "log-" + tt.name,
				TopicID:         topicID,
				ActivityType:    "flashcard",
				ReferenceID:     "card-" + tt.name,
				ReviewedAt:      1234567890,
				Rating:          1,
				ScheduledDays:   1,
				StateBeforeJSON: tt.stateBeforeJSON,
				StateAfterJSON:  tt.stateAfterJSON,
			}

			err := testRepo.InsertFSRSReviewLog(reviewLog)
			if tt.shouldFail {
				if err == nil {
					t.Fatalf("expected error for %s, got success", tt.name)
				}
				if !strings.Contains(err.Error(), tt.expectedErrorPart) {
					t.Fatalf("expected error containing %q, got: %v", tt.expectedErrorPart, err)
				}
				assertCountEquals(t, `SELECT COUNT(*) FROM fsrs_review_log WHERE id = ?`, "log-"+tt.name, 0)
			} else {
				if err != nil {
					t.Fatalf("expected success for %s, got error: %v", tt.name, err)
				}
				assertCountEquals(t, `SELECT COUNT(*) FROM fsrs_review_log WHERE id = ?`, "log-"+tt.name, 1)
			}
		})
	}
}

func TestInsertFSRSReviewLogRejectsNegativeScheduledDays(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "test-scheduled-days-topic"
	if err := testRepo.EnsureTopic(topicID, "Scheduled Days Test Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}

	reviewLog := models.FSRSReviewLog{
		ID:              "log-neg-scheduled",
		TopicID:         topicID,
		ActivityType:    "flashcard",
		ReferenceID:     "card-scheduled",
		ReviewedAt:      1234567890,
		Rating:          1,
		ScheduledDays:   -5,
		StateBeforeJSON: `{}`,
		StateAfterJSON:  `{}`,
	}

	err := testRepo.InsertFSRSReviewLog(reviewLog)
	if err == nil {
		t.Fatalf("expected error for negative scheduled_days, got success")
	}
	if !strings.Contains(err.Error(), "scheduled days must be non-negative") {
		t.Fatalf("expected 'scheduled days must be non-negative' error, got: %v", err)
	}

	assertCountEquals(t, `SELECT COUNT(*) FROM fsrs_review_log WHERE id = ?`, "log-neg-scheduled", 0)
}

func TestInitEnablesForeignKeys(t *testing.T) {
	initDBForTest(t, false, 0)

	var enabled int
	if err := testRepo.db.QueryRow(`PRAGMA foreign_keys`).Scan(&enabled); err != nil {
		t.Fatalf("PRAGMA foreign_keys failed: %v", err)
	}
	if enabled != 1 {
		t.Fatalf("expected foreign_keys pragma enabled, got %d", enabled)
	}
}

func TestTopicDeletionCascadesToFSRSTables(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "cascade-fsrs-topic"
	if err := testRepo.EnsureTopic(topicID, "Cascade FSRS Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := testRepo.CreateFlashcards(topicID, []models.Flashcard{{
		ID:      "cascade-card",
		TopicID: topicID,
		Prompt:  "Prompt?",
		Answer:  "Answer.",
		DueAt:   123,
	}}, map[string]models.FlashcardState{
		"cascade-card": {},
	}); err != nil {
		t.Fatalf("CreateFlashcards failed: %v", err)
	}
	if err := testRepo.InsertFSRSReviewLog(models.FSRSReviewLog{
		ID:              "cascade-log",
		TopicID:         topicID,
		ActivityType:    "flashcard",
		ReferenceID:     "cascade-card",
		ReviewedAt:      1234567890,
		Rating:          3,
		ScheduledDays:   2,
		StateBeforeJSON: `{}`,
		StateAfterJSON:  `{}`,
	}); err != nil {
		t.Fatalf("InsertFSRSReviewLog failed: %v", err)
	}

	if _, err := testRepo.db.Exec(`DELETE FROM topics WHERE id = ?`, topicID); err != nil {
		t.Fatalf("topic delete failed: %v", err)
	}

	assertCountEquals(t, `SELECT COUNT(*) FROM fsrs_cards WHERE id = ?`, "cascade-card", 0)
	assertCountEquals(t, `SELECT COUNT(*) FROM fsrs_review_log WHERE id = ?`, "cascade-log", 0)
}

func TestTopicDeletionCascadesToAssessmentTables(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "cascade-assessment-topic"
	if err := testRepo.EnsureTopic(topicID, "Cascade Assessment Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}

	if _, err := testRepo.db.Exec(`
		INSERT INTO written_questions (
			id, topic_id, prompt, source_heading, source_page_start, source_page_end, llm_model, prompt_version
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, "written-1", topicID, "Explain RR", "RR", 1, 2, "test-model", "written-v1"); err != nil {
		t.Fatalf("insert written_questions failed: %v", err)
	}

	if _, err := testRepo.db.Exec(`DELETE FROM topics WHERE id = ?`, topicID); err != nil {
		t.Fatalf("topic delete failed: %v", err)
	}

	assertCountEquals(t, `SELECT COUNT(*) FROM written_questions WHERE id = ?`, "written-1", 0)
}

func TestUpdateTopicPageBoundsShrinkDeletesOutOfRangeAssessmentData(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "shrink-topic"
	if err := testRepo.EnsureTopic(topicID, "Shrink Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := testRepo.UpdateTopicPageBounds(topicID, 1, 10); err != nil {
		t.Fatalf("initial UpdateTopicPageBounds failed: %v", err)
	}

	if err := testRepo.CreateWrittenQuestion(models.WrittenQuestion{
		ID:              "written-in-range",
		TopicID:         topicID,
		Prompt:          "Explain in range",
		SourcePageStart: 3,
		SourcePageEnd:   4,
	}); err != nil {
		t.Fatalf("CreateWrittenQuestion in range failed: %v", err)
	}
	if err := testRepo.CreateWrittenQuestion(models.WrittenQuestion{
		ID:              "written-out-range",
		TopicID:         topicID,
		Prompt:          "Explain out of range",
		SourcePageStart: 9,
		SourcePageEnd:   10,
	}); err != nil {
		t.Fatalf("CreateWrittenQuestion out of range failed: %v", err)
	}
	if err := testRepo.UpdateTopicPageBounds(topicID, 1, 5); err != nil {
		t.Fatalf("shrink UpdateTopicPageBounds failed: %v", err)
	}

	assertCountEquals(t, `SELECT COUNT(*) FROM written_questions WHERE id = ?`, "written-in-range", 1)
	assertCountEquals(t, `SELECT COUNT(*) FROM written_questions WHERE id = ?`, "written-out-range", 0)
}

func TestGetTotalChunkTokensFallsBackWhenTokenCountMissing(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "token-fallback-topic"
	if err := testRepo.EnsureTopic(topicID, "Token Fallback Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := testRepo.CreateChunk("token-c1", topicID, "abcdabcd", 0, 1); err != nil {
		t.Fatalf("CreateChunk c1 failed: %v", err)
	}
	if err := testRepo.CreateChunk("token-c2", topicID, "abcdefghijkl", 3, 2); err != nil {
		t.Fatalf("CreateChunk c2 failed: %v", err)
	}

	expectedC1Tokens, err := embeddings.CountTokens("abcdabcd")
	if err != nil {
		expectedC1Tokens = len("abcdabcd") / 4
		if expectedC1Tokens <= 0 {
			expectedC1Tokens = 1
		}
	}
	expectedTotal := expectedC1Tokens + 3

	total, err := testRepo.GetTotalChunkTokens(topicID)
	if err != nil {
		t.Fatalf("GetTotalChunkTokens failed: %v", err)
	}
	if total != expectedTotal {
		t.Fatalf("expected token total %d, got %d", expectedTotal, total)
	}

	rangeTotal, err := testRepo.GetTotalChunkTokensForPageRange(topicID, 1, 1)
	if err != nil {
		t.Fatalf("GetTotalChunkTokensForPageRange failed: %v", err)
	}
	if rangeTotal != expectedC1Tokens {
		t.Fatalf("expected page-range token total %d, got %d", expectedC1Tokens, rangeTotal)
	}
}

func TestCountActiveNotebooksForActiveProfile(t *testing.T) {
	initDBForTest(t, false, 0)

	// Clean up any pre-existing notebooks
	if _, err := testRepo.db.Exec("DELETE FROM notebooks"); err != nil {
		t.Fatalf("failed to clean up notebooks: %v", err)
	}

	// Create test profiles
	profileID := "prof-test-1"
	if err := testRepo.CreateProfile(models.StudyProfile{ID: profileID, Name: "Test Profile", DeadlineAt: 0}); err != nil {
		t.Fatalf("failed to insert study profile: %v", err)
	}
	otherProfileID := "prof-other"
	if err := testRepo.CreateProfile(models.StudyProfile{ID: otherProfileID, Name: "Other Profile", DeadlineAt: 0}); err != nil {
		t.Fatalf("failed to insert other study profile: %v", err)
	}

	// Insert some notebooks with various study statuses and profiles
	// Notebook 1: active, matching profile
	if _, err := testRepo.db.Exec(`
		INSERT INTO notebooks (id, title, file_path, file_type, status, study_status, profile_id, page_count)
		VALUES ('nb-1', 'Active Notebook 1', '/tmp/1.txt', 'txt', 'uploaded', 'active', ?, 1)
	`, profileID); err != nil {
		t.Fatalf("failed to insert notebook 1: %v", err)
	}

	// Notebook 2: active, profile IS NULL
	if _, err := testRepo.db.Exec(`
		INSERT INTO notebooks (id, title, file_path, file_type, status, study_status, profile_id, page_count)
		VALUES ('nb-2', 'Active Notebook 2', '/tmp/2.txt', 'txt', 'uploaded', 'active', NULL, 1)
	`); err != nil {
		t.Fatalf("failed to insert notebook 2: %v", err)
	}

	// Notebook 3: active, profile is NULL
	if _, err := testRepo.db.Exec(`
		INSERT INTO notebooks (id, title, file_path, file_type, status, study_status, profile_id, page_count)
		VALUES ('nb-3', 'Active Notebook 3', '/tmp/3.txt', 'txt', 'uploaded', 'active', NULL, 1)
	`); err != nil {
		t.Fatalf("failed to insert notebook 3: %v", err)
	}

	// Notebook 4: inactive (archived), matching profile
	if _, err := testRepo.db.Exec(`
		INSERT INTO notebooks (id, title, file_path, file_type, status, study_status, profile_id, page_count)
		VALUES ('nb-4', 'Inactive Notebook', '/tmp/4.txt', 'txt', 'uploaded', 'archived', ?, 1)
	`, profileID); err != nil {
		t.Fatalf("failed to insert notebook 4: %v", err)
	}

	// Notebook 5: active, different profile
	if _, err := testRepo.db.Exec(`
		INSERT INTO notebooks (id, title, file_path, file_type, status, study_status, profile_id, page_count)
		VALUES ('nb-5', 'Other Profile Notebook', '/tmp/5.txt', 'txt', 'uploaded', 'active', ?, 1)
	`, otherProfileID); err != nil {
		t.Fatalf("failed to insert notebook 5: %v", err)
	}

	// Test 1: Count active notebooks for profileID "prof-test-1"
	// Should match nb-1 (matching profile), nb-2 (NULL profile), nb-3 (NULL profile). Total = 3.
	count, err := testRepo.CountActiveNotebooksForActiveProfile(profileID)
	if err != nil {
		t.Fatalf("CountActiveNotebooksForActiveProfile failed: %v", err)
	}
	if count != 3 {
		t.Errorf("expected count 3, got %d", count)
	}

	// Test 2: Count active notebooks for empty profile ID ""
	// Should match nb-1, nb-2, nb-3, nb-5. Total = 4.
	countEmpty, err := testRepo.CountActiveNotebooksForActiveProfile("")
	if err != nil {
		t.Fatalf("CountActiveNotebooksForActiveProfile empty failed: %v", err)
	}
	if countEmpty != 4 {
		t.Errorf("expected count 4, got %d", countEmpty)
	}
}

func TestMarkTopicExternalHelpRequiredTx(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "topic-external-help"
	if err := testRepo.EnsureTopic(topicID, "External Help Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}

	var initialVal int
	err := testRepo.db.QueryRow("SELECT COALESCE(external_help_required, 0) FROM topics WHERE id = ?", topicID).Scan(&initialVal)
	if err != nil {
		t.Fatalf("failed to query external_help_required initially: %v", err)
	}
	if initialVal != 0 {
		t.Fatalf("expected initial external_help_required to be 0, got %d", initialVal)
	}

	// Run inside tx
	tx, err := testRepo.db.Begin()
	if err != nil {
		t.Fatalf("db.Begin failed: %v", err)
	}
	if err := testRepo.MarkTopicExternalHelpRequiredTx(tx, topicID); err != nil {
		_ = tx.Rollback()
		t.Fatalf("MarkTopicExternalHelpRequiredTx failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("tx.Commit failed: %v", err)
	}

	var finalVal int
	err = testRepo.db.QueryRow("SELECT COALESCE(external_help_required, 0) FROM topics WHERE id = ?", topicID).Scan(&finalVal)
	if err != nil {
		t.Fatalf("failed to query external_help_required after update: %v", err)
	}
	if finalVal != 1 {
		t.Fatalf("expected final external_help_required to be 1, got %d", finalVal)
	}

	// Test failure case: topic does not exist
	tx2, err := testRepo.db.Begin()
	if err != nil {
		t.Fatalf("db.Begin failed: %v", err)
	}
	defer func() { _ = tx2.Rollback() }()
	if err := testRepo.MarkTopicExternalHelpRequiredTx(tx2, "nonexistent-topic"); err == nil {
		t.Errorf("expected MarkTopicExternalHelpRequiredTx to return error for nonexistent topic, got nil")
	}
}

func TestMarkTopicExternalHelpRequiredForRangeTx(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "topic-ext-help-mid-ch"
	if err := testRepo.EnsureTopicWithStatus(topicID, "Chapter 9", "reading"); err != nil {
		t.Fatalf("EnsureTopicWithStatus failed: %v", err)
	}
	if err := testRepo.UpdateTopicPageBounds(topicID, 343, 410); err != nil {
		t.Fatalf("UpdateTopicPageBounds failed: %v", err)
	}

	// Failing a mid-chapter quiz (ending at 357 < 410) must flag external help
	// without marking the entire chapter completed.
	tx, err := testRepo.db.Begin()
	if err != nil {
		t.Fatalf("db.Begin failed: %v", err)
	}
	if err := testRepo.MarkTopicExternalHelpRequiredForRangeTx(tx, topicID, 357); err != nil {
		_ = tx.Rollback()
		t.Fatalf("MarkTopicExternalHelpRequiredForRangeTx mid-chapter failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("tx.Commit failed: %v", err)
	}

	var extHelp int
	var status string
	if err := testRepo.db.QueryRow("SELECT COALESCE(external_help_required, 0), COALESCE(status, '') FROM topics WHERE id = ?", topicID).Scan(&extHelp, &status); err != nil {
		t.Fatalf("query topic failed: %v", err)
	}
	if extHelp != 1 {
		t.Fatalf("expected external_help_required=1, got %d", extHelp)
	}
	if status == "completed" {
		t.Fatalf("expected mid-chapter topic status to remain non-completed, got %q", status)
	}

	// Failing a quiz at the end of the chapter (410 >= 410) marks it completed.
	tx2, err := testRepo.db.Begin()
	if err != nil {
		t.Fatalf("db.Begin failed: %v", err)
	}
	if err := testRepo.MarkTopicExternalHelpRequiredForRangeTx(tx2, topicID, 410); err != nil {
		_ = tx2.Rollback()
		t.Fatalf("MarkTopicExternalHelpRequiredForRangeTx end-of-chapter failed: %v", err)
	}
	if err := tx2.Commit(); err != nil {
		t.Fatalf("tx2.Commit failed: %v", err)
	}

	if err := testRepo.db.QueryRow("SELECT COALESCE(status, '') FROM topics WHERE id = ?", topicID).Scan(&status); err != nil {
		t.Fatalf("query topic status failed: %v", err)
	}
	if status != "completed" {
		t.Fatalf("expected end-of-chapter topic status to be completed, got %q", status)
	}
}

func TestNotebookCompletionPercentUsesSyllabusPages(t *testing.T) {
	initDBForTest(t, false, 0)

	topicID := "topic-ddia-syllabus"
	nbID := "nb-ddia-syllabus"
	if err := testRepo.EnsureTopicWithStatus(topicID, "All Chapters", "completed"); err != nil {
		t.Fatalf("EnsureTopicWithStatus failed: %v", err)
	}
	// PDF has 613 pages, syllabus spans 25-574 (550 pages).
	if err := testRepo.UpdateTopicPageBounds(topicID, 25, 574); err != nil {
		t.Fatalf("UpdateTopicPageBounds failed: %v", err)
	}
	if _, err := testRepo.db.Exec(`UPDATE topics SET current_page_cursor = 574 WHERE id = ?`, topicID); err != nil {
		t.Fatalf("update cursor failed: %v", err)
	}
	if err := testRepo.CreateNotebook(nbID, "DDIA", "/tmp/ddia.pdf", "pdf", topicID, "", 613, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if _, err := testRepo.db.Exec(`INSERT INTO notebook_topics (notebook_id, topic_id) VALUES (?, ?)`, nbID, topicID); err != nil {
		t.Fatalf("link notebook_topics failed: %v", err)
	}

	notebooks, err := testRepo.GetNotebooks("", "")
	if err != nil {
		t.Fatalf("GetNotebooks failed: %v", err)
	}
	var got *models.Notebook
	for i := range notebooks {
		if notebooks[i].ID == nbID {
			got = &notebooks[i]
			break
		}
	}
	if got == nil {
		t.Fatalf("notebook %s not found", nbID)
	}
	if got.CompletionPercent != 100 {
		t.Fatalf("expected CompletionPercent=100 for fully read syllabus (550/550), got %d", got.CompletionPercent)
	}
}

func TestInitOnLegacyDatabaseAddsMissingColumns(t *testing.T) {
	tempDB, err := os.CreateTemp("", "legacy_test_*.db")
	if err != nil {
		t.Fatalf("failed to create temp db: %v", err)
	}
	tempDBPath := tempDB.Name()
	_ = tempDB.Close()
	defer func() { _ = os.Remove(tempDBPath) }()

	// Pre-create llm_settings table with legacy schema (missing max_input_tokens and max_output_tokens)
	sqlDB, err := sql.Open("sqlite3", tempDBPath)
	if err != nil {
		t.Fatalf("failed to open temp db: %v", err)
	}
	_, err = sqlDB.Exec(`
		CREATE TABLE llm_settings (
			tier TEXT PRIMARY KEY,
			provider TEXT NOT NULL,
			base_url TEXT NOT NULL,
			model TEXT NOT NULL,
			timeout_ms INTEGER NOT NULL DEFAULT 60000,
			api_key_source TEXT NOT NULL DEFAULT 'keyring',
			has_api_key BOOLEAN NOT NULL DEFAULT 0
		);
	`)
	if err != nil {
		_ = sqlDB.Close()
		t.Fatalf("failed to create legacy table: %v", err)
	}
	_ = sqlDB.Close()

	// Init should run alterStatements before seed inserts and succeed
	repo, err := Init(tempDBPath, "")
	if err != nil {
		t.Fatalf("Init failed on legacy database: %v", err)
	}
	defer func() { _ = repo.Close() }()

	settings, err := repo.GetLLMSettings()
	if err != nil {
		t.Fatalf("GetLLMSettings failed after migration: %v", err)
	}
	if settings == nil || settings.Fast.MaxInputTokens == 0 {
		t.Fatalf("expected valid LLM settings with max_input_tokens populated, got %+v", settings)
	}
}

func TestUserSettingsQuizAndTutorStylePersistence(t *testing.T) {
	initDBForTest(t, false, 0)

	settings, err := testRepo.GetUserSettings()
	if err != nil {
		t.Fatalf("GetUserSettings failed: %v", err)
	}
	if settings.QuizQuestionCount != 8 {
		t.Fatalf("expected default QuizQuestionCount 8, got %d", settings.QuizQuestionCount)
	}
	if settings.QuizPassingScore != 70 {
		t.Fatalf("expected default QuizPassingScore 70, got %d", settings.QuizPassingScore)
	}
	if settings.TutorStyle != "socratic" {
		t.Fatalf("expected default TutorStyle 'socratic', got %q", settings.TutorStyle)
	}
	if settings.MaxActiveNotebooks != 4 {
		t.Fatalf("expected default MaxActiveNotebooks 4, got %d", settings.MaxActiveNotebooks)
	}
	if settings.StudySlotsJSON != "[]" {
		t.Fatalf("expected default StudySlotsJSON '[]', got %q", settings.StudySlotsJSON)
	}

	settings.QuizQuestionCount = 5
	settings.QuizPassingScore = 80
	settings.TutorStyle = "direct"
	settings.MaxActiveNotebooks = 10
	settings.StudySlotsJSON = `[{"start":"09:00","end":"10:00"}]`

	if err := testRepo.UpdateUserSettings(*settings); err != nil {
		t.Fatalf("UpdateUserSettings failed: %v", err)
	}

	updated, err := testRepo.GetUserSettings()
	if err != nil {
		t.Fatalf("GetUserSettings after update failed: %v", err)
	}
	if updated.QuizQuestionCount != 5 {
		t.Fatalf("expected updated QuizQuestionCount 5, got %d", updated.QuizQuestionCount)
	}
	if updated.QuizPassingScore != 80 {
		t.Fatalf("expected updated QuizPassingScore 80, got %d", updated.QuizPassingScore)
	}
	if updated.TutorStyle != "direct" {
		t.Fatalf("expected updated TutorStyle 'direct', got %q", updated.TutorStyle)
	}
	if updated.MaxActiveNotebooks != 10 {
		t.Fatalf("expected updated MaxActiveNotebooks 10, got %d", updated.MaxActiveNotebooks)
	}
	if updated.StudySlotsJSON != `[{"start":"09:00","end":"10:00"}]` {
		t.Fatalf("expected updated StudySlotsJSON '[{\"start\":\"09:00\",\"end\":\"10:00\"}]', got %q", updated.StudySlotsJSON)
	}
}

func TestNotebookRepoFixes(t *testing.T) {
	initDBForTest(t, false, 0)

	notebookID := "nb-fixes-1"
	topicID := "topic-fixes-1"
	seedTestNotebookWithTopic(t, notebookID, topicID, "", 1, 1)

	groups := []NotebookTopicIngestionGroup{{
		TopicID: topicID,
		Chunks: []NotebookChunkInput{
			{ID: "c-fix-1", Text: "sample chunk text", TokenCount: 3, PageNum: 1},
		},
	}}

	if err := testRepo.IngestNotebookContentByTopic(notebookID, groups); err != nil {
		t.Fatalf("IngestNotebookContentByTopic failed: %v", err)
	}

	// Verify chunk hash was populated by insertChunkRowRepo
	var hashVal string
	err := testRepo.db.QueryRow(`SELECT chunk_hash FROM chunks WHERE id = ?`, "c-fix-1").Scan(&hashVal)
	if err != nil || hashVal == "" {
		t.Fatalf("expected non-empty chunk_hash, got err=%v hash=%q", err, hashVal)
	}

	// Verify DeleteNotebook deletes chunk via notebook_chunks link
	if err := testRepo.DeleteNotebook(notebookID); err != nil {
		t.Fatalf("DeleteNotebook failed: %v", err)
	}
	assertCountEquals(t, `SELECT COUNT(*) FROM chunks WHERE id = ?`, "c-fix-1", 0)
}

func TestLLMPromptLoggingPersistence(t *testing.T) {
	initDBForTest(t, false, 0)

	// Default should be false
	enabled, err := testRepo.GetLLMPromptLogging()
	if err != nil {
		t.Fatalf("GetLLMPromptLogging failed: %v", err)
	}
	if enabled {
		t.Fatalf("expected default llm_prompt_logging to be false, got true")
	}

	// Update to true
	if err := testRepo.SetLLMPromptLogging(true); err != nil {
		t.Fatalf("SetLLMPromptLogging(true) failed: %v", err)
	}
	enabled, err = testRepo.GetLLMPromptLogging()
	if err != nil || !enabled {
		t.Fatalf("expected llm_prompt_logging true, got %v (err: %v)", enabled, err)
	}

	// Verify GetUserSettings also reflects this
	settings, err := testRepo.GetUserSettings()
	if err != nil {
		t.Fatalf("GetUserSettings failed: %v", err)
	}
	if !settings.LLMPromptLogging {
		t.Fatalf("expected UserSettings.LLMPromptLogging true, got false")
	}

	// Update back to false
	if err := testRepo.SetLLMPromptLogging(false); err != nil {
		t.Fatalf("SetLLMPromptLogging(false) failed: %v", err)
	}
	enabled, err = testRepo.GetLLMPromptLogging()
	if err != nil || enabled {
		t.Fatalf("expected llm_prompt_logging false, got %v (err: %v)", enabled, err)
	}
}

func TestLogLevelPersistence(t *testing.T) {
	initDBForTest(t, false, 0)

	// Default should be INFO
	lvl, err := testRepo.GetLogLevel()
	if err != nil {
		t.Fatalf("GetLogLevel failed: %v", err)
	}
	if lvl != "INFO" {
		t.Fatalf("expected default log_level to be INFO, got %s", lvl)
	}

	// Update to DEBUG via SetLogLevel
	if err := testRepo.SetLogLevel("DEBUG"); err != nil {
		t.Fatalf("SetLogLevel(DEBUG) failed: %v", err)
	}
	lvl, err = testRepo.GetLogLevel()
	if err != nil || lvl != "DEBUG" {
		t.Fatalf("expected log_level DEBUG, got %v (err: %v)", lvl, err)
	}

	// Verify GetUserSettings also reflects this
	settings, err := testRepo.GetUserSettings()
	if err != nil {
		t.Fatalf("GetUserSettings failed: %v", err)
	}
	if settings.LogLevel != "DEBUG" {
		t.Fatalf("expected UserSettings.LogLevel DEBUG, got %s", settings.LogLevel)
	}

	// Update via UpdateUserSettings
	settings.LogLevel = "WARN"
	if err := testRepo.UpdateUserSettings(*settings); err != nil {
		t.Fatalf("UpdateUserSettings failed: %v", err)
	}
	lvl, err = testRepo.GetLogLevel()
	if err != nil || lvl != "WARN" {
		t.Fatalf("expected log_level WARN, got %v (err: %v)", lvl, err)
	}
}

