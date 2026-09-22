package triage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/rank"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/situation"
)

// BuildPrompt is the instruction and the situation snapshot sent with the clip.
func BuildPrompt(sit situation.Context) string {
	return fmt.Sprintf(`You rank detections for a human security dispatcher.
You never decide to ignore, suppress, or close an alert. Dispatchers decide.
If you are unsure, lower confidence. Do not lower severity to express uncertainty.
Describe only what is visible in the clip and the context below.
Return JSON {"severity":"critical|high|medium|low|info","confidence":0 to 1,"reason":"one sentence"}.
The reason must be one sentence and name what was observed, where, and how that compares to the expected pattern.

Tenant: %s
Site: %s (%s)
Camera: %s
Local time: %s %s (%s)
Object class from the camera: %s
Scenario: %s (%s)
Expected pattern: %s
Recent history: %s
`, sit.TenantName, sit.SiteName, sit.SiteKind, sit.CameraName,
		sit.LocalDate, sit.LocalTime, sit.Timezone,
		sit.ObjectClass, sit.Scenario, sit.ScenarioType,
		sit.Expectation, sit.RecentSummary)
}

// VLM calls an OpenAI-compatible chat completions endpoint with the clip frame.
type VLM struct {
	Endpoint string
	Model    string
	APIKey   string
	Client   *http.Client
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

type modelJSON struct {
	Severity   string  `json:"severity"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason"`
}

func (v VLM) Assess(ctx context.Context, sit situation.Context, frame []byte) (Assessment, error) {
	if v.Endpoint == "" {
		return Assessment{}, fmt.Errorf("vision endpoint is not configured")
	}
	if len(frame) == 0 {
		return Assessment{}, fmt.Errorf("vision ranker received no clip")
	}
	dataURL := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(frame)
	body, err := json.Marshal(chatRequest{
		Model: v.Model,
		Messages: []chatMessage{
			{Role: "system", Content: "You write one-sentence observations for security dispatchers. You never suppress an alert."},
			{Role: "user", Content: []map[string]any{
				{"type": "text", "text": BuildPrompt(sit)},
				{"type": "image_url", "image_url": map[string]string{"url": dataURL}},
			}},
		},
	})
	if err != nil {
		return Assessment{}, err
	}
	endpoint := strings.TrimRight(v.Endpoint, "/")
	if !strings.HasSuffix(endpoint, "/v1/chat/completions") {
		endpoint += "/v1/chat/completions"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return Assessment{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if v.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+v.APIKey)
	}
	client := v.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return Assessment{}, err
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Assessment{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Assessment{}, fmt.Errorf("vision ranker returned %s", resp.Status)
	}
	var parsed chatResponse
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return Assessment{}, fmt.Errorf("vision ranker response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return Assessment{}, fmt.Errorf("vision ranker returned no assessment")
	}
	raw := stripFence(parsed.Choices[0].Message.Content)
	var out modelJSON
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return Assessment{}, fmt.Errorf("vision ranker assessment: %w", err)
	}
	return Assessment{
		Severity:   rank.Severity(strings.ToLower(strings.TrimSpace(out.Severity))),
		Confidence: out.Confidence,
		Reason:     out.Reason,
	}, nil
}

func stripFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	if i := strings.LastIndex(s, "```"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}
