# Feynman-Only Understanding Check Submission Fix

## Problem
Submitting an Understanding Check in `feynman_only` mode failed with:
`quiz answers are required to submit quiz`

## Root Cause
`ExecuteQueueTransition` in `internal/study/queue_transition.go` guarded `EventSubmitQuiz` with:
```go
if len(req.QuizAnswers) == 0 {
    return TransitionResult{}, fmt.Errorf("quiz answers are required to submit quiz")
}
```
Because `feynman_only` tasks have 0 multiple-choice questions (`QuizAnswers` is empty) and only supply `ReflectionText`, the transition rejected the submission before reaching `SubmitQuizAttemptWithReflection`.

## Fix
Updated `EventSubmitQuiz` in `internal/study/queue_transition.go` to require either `QuizAnswers` or non-empty `ReflectionText`:
```go
if len(req.QuizAnswers) == 0 && strings.TrimSpace(req.ReflectionText) == "" {
    return TransitionResult{}, fmt.Errorf("quiz answers or reflection are required to submit quiz")
}
```

## How `feynman_only` Works Currently
- `SubmitQuizAttemptWithReflection` (`internal/study/quiz_sync.go`) sets `score = 100` and `passed = true` when `payload.Mode == "feynman_only"`.
- `EvaluateFeynmanReflection` generates `FeynmanReflectionFeedback` from the user's explanation and the notebook/page range.
- It does not currently fail or trigger remedial re-reads.

## Verification
- `go test -short ./internal/study/...` passed (`ok ai-tutor/internal/study 5.396s`).
