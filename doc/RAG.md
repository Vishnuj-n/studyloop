# AI Tutor RAG Architecture

**Legacy note:** Older docs used `blocks`/`block_vectors`. Live schema uses `chunks` and RAG embedding store (sqlite-vec). See `doc/SCHEMA.md`.

---

## 1. Purpose

RAG grounds answers in the learner's material using hybrid vector and keyword search.

## 2. Scope

Reader AI supports current page, current chapter, and entire notebook scopes. Study tasks supply their own notebook, topic, and page context. The interactive Socratic tutor can pass conversation history to its own endpoint.

## 3. Retrieval Inputs

`AskReaderAI` accepts the notebook and topic IDs, question, scope, and page context. Search returns matching content chunks.

## 4. Content Structure

**Sliding Window & Markdown-Aware Chunking:**
- **RAG Embedding Chunk Target**: ~500 words (bounds: [350, 650] words)
- **Reading Task Session Window**: 3,000 words by default (`target_session_words`)
- **Storage**: `chunks` table linked to topics
- **Retrieval**: top-k chunks via sqlite-vec within the selected page, chapter, or notebook scope
- **Production Model**: Nomic Embed Text v1.5 (INT8 ONNX quantized, 768-d)

### 4.1 Pro Extension Ingestion (Deep Structured PDF & Markdown)
- **Engine**: PyMuPDF4LLM (`deep_pdf` extension) converts documents to structured Markdown.
- **Markdown-Aware Chunking**: Uses `SplitMarkdownIntoChunks` (500-word target) to align splits with `#` / `##` headings while preserving tables (`|---|`) and code fences (` ``` `) as unbroken semantic units.
- **Heading Context**: Chunk text retains heading metadata for higher retrieval precision.

## 5. Retrieval Pipeline

```text
User question
  → validate active topic/notebook scope
  → embed query (ONNX) + tokenize query (lexical TF)
  → execute dense vector search + lexical keyword search concurrently
  → Reciprocal Rank Fusion (Hybrid RRF, K=60):
      Score(chunk) = sum( 1 / (60 + rank_m + 1) )
  → select top-k matches
  → assemble prompt within token budget
  → call OpenAI-compatible model once
  → return answer with citations
```

RRF combines exact keyword matching (for code symbols, numbers, definitions) with dense semantic similarity, with automatic graceful degradation if either branch produces 0 matches. When ONNX embeddings or `sqlite-vec` are unavailable (including `!cgo` builds where `embedder` is `nil` or `Embed` returns an error), `internal/retrieval/engine.go` falls back to lexical TF-cosine search. If neither vector nor lexical search exceeds `minLexicalScoreThreshold` (`0.05`), it returns the top lexical chunks.

## 5.1 Vector Storage

Embeddings stored in sqlite-vec virtual table. Single persistent connection required (extensions are connection-scoped).

**Storage:** Single SQLite connection with vec0 loaded at `db.Init()`. Embeddings in sqlite-vec; relational rows reference chunk ids.

**Retrieval:** Use the requested notebook, topic, and page context to filter candidates, then return ranked chunk content.

**Constraints:** Connection pool = 1. Embeddings JSON-serialized before SQL binding.

## 6. Prompt Assembly

Combines user request with minimum supporting context. Prompt includes: user question, topic metadata, retrieved chunks, output instructions.

**Rules:** Keep only most relevant chunks. Strict max token budget. Prefer concise answers unless UI requests longer explanation.

## 7. Token Budgeting

Reserve tokens for response first. Allocate remainder to context. Drop lower-ranked chunks when exceeded. Prefer fewer high-signal chunks. Don't partially force in chunks that don't fit.

## 8. Answer Behavior

Grounded explanations, not chat history. Cite sections when possible. Focus on user question. Ask user to return to Reader if context insufficient. Don't invent knowledge not in retrieved context.

## 9. Failure Modes

- No active topic → clear guidance message
- Retrieval returns nothing → state topic content insufficient
- AI unavailable → explicit online-required error
- Never fabricate or switch topics silently

## 10. What RAG Does Not Do

No global knowledge search. No chat memory. No agent planning. No background autonomous retriever.

## 11. Related Data

- `chunks` table: content
- sqlite-vec virtual table: embeddings (referenced from `chunks` via `embedding_ref`)
- Task context provides notebook and topic IDs and any applicable page bounds
- UI shows chunk reference for traceability

## 12. Local Embedding Pipeline
 
1. Tokenize with `asset/tokenizer.json` (Hugging Face format)
2. Generate embeddings with ONNX (`yalue/onnxruntime_go`, `asset/model_int8.onnx`):
   - Single inference: `Embed(text)`
   - Mini-batch inference: `EmbedBatch(texts)` with dynamic mini-batch padding (batch size selected by caller)
3. Persist: chunk text in relational tables, vectors in sqlite-vec virtual table
4. Retrieve top-k: embed query → pre-filter by topic_id/page_num → hybrid vector + lexical search via Reciprocal Rank Fusion (RRF, K=60)
5. Build token-budgeted prompt → call LLM once → return answer + citations

## 13. Windows Runtime Assets & Provenance

Required in `asset/`:
- `onnxruntime.dll` (Microsoft ONNX Runtime v1.24.x)
- `vec0.dll` (`sqlite-vec` v0.1.9)
- `model_int8.onnx` (`nomic-ai/nomic-embed-text-v1.5` INT8 quantized)
- `tokenizer.json` (`nomic-ai/nomic-embed-text-v1.5` Hugging Face tokenizer)

Missing runtime assets cause `NewOnnxEmbedder` to return an explicit setup error (no synthetic vectors). However, when the embedder or `sqlite-vec` search is unavailable at query time, `retrieval.Engine` falls back to lexical TF-cosine search (`internal/retrieval/engine.go`). Full metadata, hashes, and upstream URLs are tracked in [`asset/manifest.json`](../asset/manifest.json) and [`asset/README.md`](../asset/README.md).

## 14. Build Constraints

- **No CGO required on Windows / `!cgo` builds**: Standard Windows builds compile without CGO using stub files: `internal/db/extension_nocgo.go` (`setExtensionPath` is a no-op warning) and `internal/embeddings/onnx_nocgo.go` (`OnnxEmbedder` methods return CGO-disabled errors; `retrieval.Engine` falls back to lexical TF-cosine search).
- **Vector / ONNX builds**: CGO (`CGO_ENABLED=1`) is required only to enable `internal/embeddings/onnx.go` (`//go:build cgo`) and `sqlite-vec` extension loading via `internal/db/extension_cgo.go` (`//go:build cgo`). Build with: `go build -tags sqlite_extension .`
