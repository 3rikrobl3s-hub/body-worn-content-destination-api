package twelvelabs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// Client is the TwelveLabs integration surface.
// Indexing uses Marengo via POST /indexes/{id}/indexed-assets.
// Analysis/summary uses Pegasus via POST /analyze/tasks.
type Client interface {
	Configured() bool
	IndexAndAnalyze(ctx context.Context, videoURL, filename string) (Result, error)
}

type Result struct {
	IndexID        string
	AssetID        string
	IndexedAssetID string
	AnalyzeTaskID  string
	Summary        string
	Skipped        bool
	SkipReason     string
}

const SkipNotConfigured = "skipped / not configured"

type HTTPClient struct {
	APIKey    string
	BaseURL   string
	IndexID   string
	HTTP      *http.Client
	PollEvery time.Duration
	PollLimit time.Duration
}

func New(apiKey, baseURL, indexID string) *HTTPClient {
	if baseURL == "" {
		baseURL = "https://api.twelvelabs.io/v1.3"
	}
	return &HTTPClient{
		APIKey:    strings.TrimSpace(apiKey),
		BaseURL:   strings.TrimRight(baseURL, "/"),
		IndexID:   strings.TrimSpace(indexID),
		HTTP:      &http.Client{Timeout: 60 * time.Second},
		PollEvery: 5 * time.Second,
		PollLimit: 20 * time.Minute,
	}
}

func (c *HTTPClient) Configured() bool {
	return c != nil && c.APIKey != ""
}

func (c *HTTPClient) IndexAndAnalyze(ctx context.Context, videoURL, filename string) (Result, error) {
	if !c.Configured() {
		return Result{Skipped: true, SkipReason: SkipNotConfigured}, nil
	}
	indexID, err := c.ensureIndex(ctx)
	if err != nil {
		return Result{}, err
	}
	assetID, err := c.createAssetFromURL(ctx, videoURL, filename)
	if err != nil {
		return Result{}, err
	}
	if err := c.pollAsset(ctx, assetID); err != nil {
		return Result{}, err
	}
	indexedID, err := c.indexAsset(ctx, indexID, assetID)
	if err != nil {
		return Result{}, err
	}
	if err := c.pollIndexed(ctx, indexID, indexedID); err != nil {
		return Result{}, err
	}
	taskID, summary, err := c.analyze(ctx, assetID)
	if err != nil {
		return Result{}, err
	}
	return Result{
		IndexID:        indexID,
		AssetID:        assetID,
		IndexedAssetID: indexedID,
		AnalyzeTaskID:  taskID,
		Summary:        summary,
	}, nil
}

func (c *HTTPClient) ensureIndex(ctx context.Context) (string, error) {
	if c.IndexID != "" {
		return c.IndexID, nil
	}
	body := map[string]any{
		"index_name": fmt.Sprintf("video-intel-%d", time.Now().Unix()),
		"models": []map[string]any{
			{"model_name": "marengo3.0", "model_options": []string{"visual", "audio"}},
			{"model_name": "pegasus1.2", "model_options": []string{"visual", "audio"}},
		},
	}
	var resp struct {
		ID string `json:"_id"`
	}
	if err := c.json(ctx, http.MethodPost, "/indexes", body, http.StatusCreated, &resp); err != nil {
		return "", err
	}
	if resp.ID == "" {
		return "", fmt.Errorf("twelvelabs: create index returned empty id")
	}
	c.IndexID = resp.ID
	return resp.ID, nil
}

func (c *HTTPClient) createAssetFromURL(ctx context.Context, videoURL, filename string) (string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("method", "url")
	_ = w.WriteField("url", videoURL)
	if filename != "" {
		_ = w.WriteField("filename", filename)
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/assets", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("x-api-key", c.APIKey)
	req.Header.Set("Content-Type", w.FormDataContentType())
	res, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusCreated && res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("twelvelabs POST /assets: %s: %s", res.Status, truncate(raw))
	}
	var resp struct {
		ID string `json:"_id"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", err
	}
	if resp.ID == "" {
		return "", fmt.Errorf("twelvelabs: create asset returned empty id")
	}
	return resp.ID, nil
}

func (c *HTTPClient) pollAsset(ctx context.Context, id string) error {
	deadline := time.Now().Add(c.pollLimit())
	for {
		var resp struct {
			Status string `json:"status"`
		}
		if err := c.json(ctx, http.MethodGet, "/assets/"+id, nil, http.StatusOK, &resp); err != nil {
			return err
		}
		switch resp.Status {
		case "ready":
			return nil
		case "failed":
			return fmt.Errorf("twelvelabs asset %s failed", id)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("twelvelabs asset %s timed out (status %s)", id, resp.Status)
		}
		if err := sleep(ctx, c.pollEvery()); err != nil {
			return err
		}
	}
}

func (c *HTTPClient) indexAsset(ctx context.Context, indexID, assetID string) (string, error) {
	var resp struct {
		ID string `json:"_id"`
	}
	if err := c.json(ctx, http.MethodPost, "/indexes/"+indexID+"/indexed-assets", map[string]any{
		"asset_id": assetID,
	}, http.StatusAccepted, &resp); err != nil {
		// Some deployments return 201.
		if err2 := c.json(ctx, http.MethodPost, "/indexes/"+indexID+"/indexed-assets", map[string]any{
			"asset_id": assetID,
		}, http.StatusCreated, &resp); err2 != nil {
			return "", err
		}
	}
	if resp.ID == "" {
		return "", fmt.Errorf("twelvelabs: indexed-assets returned empty id")
	}
	return resp.ID, nil
}

func (c *HTTPClient) pollIndexed(ctx context.Context, indexID, indexedID string) error {
	deadline := time.Now().Add(c.pollLimit())
	for {
		var resp struct {
			Status string `json:"status"`
		}
		if err := c.json(ctx, http.MethodGet, "/indexes/"+indexID+"/indexed-assets/"+indexedID, nil, http.StatusOK, &resp); err != nil {
			return err
		}
		switch resp.Status {
		case "ready":
			return nil
		case "failed":
			return fmt.Errorf("twelvelabs indexed asset %s failed", indexedID)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("twelvelabs indexed asset %s timed out (status %s)", indexedID, resp.Status)
		}
		if err := sleep(ctx, c.pollEvery()); err != nil {
			return err
		}
	}
}

func (c *HTTPClient) analyze(ctx context.Context, assetID string) (string, string, error) {
	var created struct {
		TaskID string `json:"task_id"`
		Status string `json:"status"`
	}
	body := map[string]any{
		"video":      map[string]any{"type": "asset_id", "asset_id": assetID},
		"model_name": "pegasus1.2",
		"prompt":     "Summarize this video in 2-3 sentences, highlighting the main topic, key events, and concluding remarks.",
	}
	if err := c.json(ctx, http.MethodPost, "/analyze/tasks", body, http.StatusAccepted, &created); err != nil {
		if err2 := c.json(ctx, http.MethodPost, "/analyze/tasks", body, http.StatusCreated, &created); err2 != nil {
			return "", "", err
		}
	}
	if created.TaskID == "" {
		return "", "", fmt.Errorf("twelvelabs: analyze task returned empty id")
	}
	deadline := time.Now().Add(c.pollLimit())
	for {
		var resp struct {
			Status string `json:"status"`
			Result struct {
				Data string `json:"data"`
			} `json:"result"`
		}
		if err := c.json(ctx, http.MethodGet, "/analyze/tasks/"+created.TaskID, nil, http.StatusOK, &resp); err != nil {
			return created.TaskID, "", err
		}
		switch resp.Status {
		case "ready":
			return created.TaskID, resp.Result.Data, nil
		case "failed":
			return created.TaskID, "", fmt.Errorf("twelvelabs analyze task %s failed", created.TaskID)
		}
		if time.Now().After(deadline) {
			return created.TaskID, "", fmt.Errorf("twelvelabs analyze task %s timed out", created.TaskID)
		}
		if err := sleep(ctx, c.pollEvery()); err != nil {
			return created.TaskID, "", err
		}
	}
}

func (c *HTTPClient) json(ctx context.Context, method, path string, body any, want int, dest any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("x-api-key", c.APIKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		return fmt.Errorf("twelvelabs %s %s: %s: %s", method, path, res.Status, truncate(raw))
	}
	if dest == nil || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dest)
}

func (c *HTTPClient) pollEvery() time.Duration {
	if c.PollEvery > 0 {
		return c.PollEvery
	}
	return 5 * time.Second
}

func (c *HTTPClient) pollLimit() time.Duration {
	if c.PollLimit > 0 {
		return c.PollLimit
	}
	return 20 * time.Minute
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func truncate(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 400 {
		return s[:400]
	}
	return s
}

// SkipClient always records a skipped / not configured result.
type SkipClient struct{}

func (SkipClient) Configured() bool { return false }

func (SkipClient) IndexAndAnalyze(context.Context, string, string) (Result, error) {
	return Result{Skipped: true, SkipReason: SkipNotConfigured}, nil
}

// Fake is a test double.
type Fake struct {
	On  bool
	Out Result
	Err error
}

func (f *Fake) Configured() bool { return f.On }

func (f *Fake) IndexAndAnalyze(context.Context, string, string) (Result, error) {
	if !f.On {
		return Result{Skipped: true, SkipReason: SkipNotConfigured}, nil
	}
	if f.Err != nil {
		return Result{}, f.Err
	}
	if f.Out.AssetID == "" {
		return Result{IndexID: "idx", AssetID: "asset", IndexedAssetID: "indexed", AnalyzeTaskID: "task", Summary: "ok"}, nil
	}
	return f.Out, nil
}
