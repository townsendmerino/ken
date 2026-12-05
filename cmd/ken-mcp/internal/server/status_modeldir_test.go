package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	kenmcp "github.com/townsendmerino/ken/mcp"
)

// statusModels calls the status tool of srvCfg's server and returns the
// embedding and rerank model directories and whether each is present.
func statusModels(t *testing.T, srvCfg kenmcp.Config) (embedDir string, embedPresent bool, rerankDir string, rerankPresent bool) {
	t.Helper()
	srv := kenmcp.NewServer(srvCfg)
	clientT, serverT := sdk.NewInMemoryTransports()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go func() { _ = srv.Run(ctx, serverT) }()
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "0"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	res, err := sess.CallTool(ctx, &sdk.CallToolParams{Name: "status", Arguments: map[string]any{"output": "json"}})
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		EmbedModel struct {
			Dir     string
			Present bool
		}
		RerankModel struct {
			Dir     string
			Present bool
		}
	}
	text := res.Content[0].(*sdk.TextContent).Text
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("status json: %v\n%s", err, text)
	}
	return out.EmbedModel.Dir, out.EmbedModel.Present, out.RerankModel.Dir, out.RerankModel.Present
}

func fakeModelDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "model.safetensors"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return d
}

// ken-mcp loads its models from KEN_MCP_MODEL_DIR / KEN_MCP_RERANK_MODEL_DIR;
// the status tool must report on those directories, not on the CLI's
// KEN_MODEL_DIR / KEN_RERANK_MODEL_DIR or the ~/.ken defaults.
func TestStatusTool_ReportsServerModelDirs(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // ~/.ken/model and ~/.ken/rerank-model are empty
	t.Setenv("KEN_MODEL_DIR", "")
	t.Setenv("KEN_RERANK_MODEL_DIR", "")
	embed, rerank := fakeModelDir(t), fakeModelDir(t)
	t.Setenv("KEN_MCP_MODEL_DIR", embed)
	t.Setenv("KEN_MCP_RERANK", "1")
	t.Setenv("KEN_MCP_RERANK_MODEL_DIR", rerank)
	t.Setenv("KEN_MCP_MODE", "hybrid")
	t.Setenv("KEN_MCP_AUTO_FETCH", "0")
	cfg := LoadConfig(testLogger())
	cache := kenmcp.NewCache(1, func(context.Context, string) (*kenmcp.RepoBundle, func(), error) {
		return &kenmcp.RepoBundle{}, nil, nil
	})
	defer cache.Close()

	srvCfg := kenmcp.Config{Cache: cache}
	withModelDirs(&srvCfg, cfg) // as Run does
	ed, ep, rd, rp := statusModels(t, srvCfg)
	if ed != embed || !ep || rd != rerank || !rp {
		t.Fatalf("status reports embed=%q present=%v rerank=%q present=%v; the server loads from embed=%q rerank=%q",
			ed, ep, rd, rp, embed, rerank)
	}
}
