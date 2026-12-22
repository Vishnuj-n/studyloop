package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"ai-tutor/internal/db"
	"ai-tutor/internal/embeddings"
	"ai-tutor/internal/retrieval"
	appRuntime "ai-tutor/internal/runtime"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	// Stdio MCP servers must keep stdout strictly for JSON-RPC messages.
	log.SetOutput(os.Stderr)

	dbPath := os.Getenv("STUDYLOOP_DB_PATH")
	if dbPath == "" {
		var err error
		dbPath, err = appRuntime.ResolveDBPath()
		if err != nil {
			fmt.Fprintf(os.Stderr, "failed to resolve database path (or set STUDYLOOP_DB_PATH): %v\n", err)
			os.Exit(1)
		}
	}
	if _, err := os.Stat(dbPath); err != nil {
		fmt.Fprintf(os.Stderr, "database not accessible at %s: %v\n", dbPath, err)
		os.Exit(1)
	}

	vec0Path := os.Getenv("STUDYLOOP_VEC0_PATH")
	repo, err := db.Init(dbPath, vec0Path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to initialize database: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = repo.Close() }()

	engine, ragAvailable := initRAGIfEnabled(repo)

	server := mcp.NewServer(&mcp.Implementation{
		Name:    "studyloop",
		Version: "1.0.0",
	}, nil)

	registerTools(server, &serverDeps{
		repo:         repo,
		engine:       engine,
		ragAvailable: ragAvailable,
	})

	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		fmt.Fprintf(os.Stderr, "MCP server error: %v\n", err)
		os.Exit(1)
	}
}

// initRAGIfEnabled initializes the ONNX embedder and retrieval engine only when
// RAG is enabled in user_settings, sqlite-vec is loaded, and model paths are configured.
// Otherwise it returns (nil, false) so search_knowledge is simply omitted.
func initRAGIfEnabled(repo *db.Repository) (*retrieval.Engine, bool) {
	ragEnabled, err := repo.GetRAGEnabled()
	if err != nil {
		log.Printf("studyloop-mcp: could not read rag_enabled setting; disabling search_knowledge: %v", err)
		return nil, false
	}
	if !ragEnabled {
		return nil, false
	}
	if !repo.IsVecExtensionLoaded() {
		log.Printf("studyloop-mcp: sqlite-vec extension not loaded; disabling search_knowledge")
		return nil, false
	}

	modelPath := os.Getenv("STUDYLOOP_ONNX_MODEL_PATH")
	tokenizerPath := os.Getenv("STUDYLOOP_ONNX_TOKENIZER_PATH")
	runtimePath := os.Getenv("STUDYLOOP_ONNX_RUNTIME_PATH")
	if modelPath == "" || tokenizerPath == "" || runtimePath == "" {
		log.Printf("studyloop-mcp: ONNX env vars incomplete; disabling search_knowledge")
		return nil, false
	}

	emb, err := embeddings.NewOnnxEmbedder(modelPath, tokenizerPath, runtimePath)
	if err != nil {
		log.Printf("studyloop-mcp: failed to initialize ONNX embedder; disabling search_knowledge: %v", err)
		return nil, false
	}

	return retrieval.NewEngine(repo, emb), true
}
