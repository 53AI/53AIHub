package normalize

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"context"

	"github.com/53AI/53AIHub/common/utils/env"
)

// Report is the optimizer result returned by file-service.
type Report struct {
	Status          string         `json:"status"`
	Strategy        string         `json:"strategy"`
	Reason          string         `json:"reason,omitempty"`
	SourceSize      int64          `json:"source_size"`
	OptimizedSize   int64          `json:"optimized_size"`
	Ratio           float64        `json:"ratio"`
	DurationMS      int64          `json:"duration_ms"`
	ImagesTotal     int            `json:"images_total,omitempty"`
	ImagesOptimized int            `json:"images_optimized,omitempty"`
	PageCount       int            `json:"page_count,omitempty"`
	Checks          map[string]any `json:"checks,omitempty"`
	Warnings        []string       `json:"warnings,omitempty"`
	OutputURL       string         `json:"output_url,omitempty"`
}

// Client talks to the file-service optimizer endpoints.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// NewClient builds an optimizer client from DOC_OPTIMIZE_* / DOC_CONVERT_* env.
// It returns nil when no optimizer endpoint is configured, so callers can skip
// normalization on deployments that do not run file-service.
func NewClient() *Client {
	base := strings.TrimRight(strings.TrimSpace(env.String("DOC_OPTIMIZE_BASE_URL", env.String("DOC_CONVERT_BASE_URL", ""))), "/")
	if base == "" {
		return nil
	}
	timeoutSeconds := env.Int("DOC_OPTIMIZE_TIMEOUT", 600)
	if timeoutSeconds <= 0 {
		timeoutSeconds = 600
	}
	return &Client{
		baseURL: base,
		apiKey:  env.String("DOC_OPTIMIZE_API_KEY", env.String("DOC_CONVERT_API_KEY", "")),
		http:    &http.Client{Timeout: time.Duration(timeoutSeconds) * time.Second},
	}
}

// OptimizeBytes uploads the document body to file-service and receives the
// optimized bytes back. Every storage backend uses this byte-relay path; OSS
// pre-signed GET/PUT URLs are deliberately avoided because the GET URL returned
// 404 when file-service tried to download the source.
func (c *Client) OptimizeBytes(ctx context.Context, filename, strategy string, content []byte) (*Report, []byte, error) {
	if c == nil || c.baseURL == "" {
		return nil, nil, fmt.Errorf("optimizer endpoint not configured")
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		return nil, nil, err
	}
	if _, err := part.Write(content); err != nil {
		return nil, nil, err
	}
	if strategy != "" {
		_ = w.WriteField("strategy", strategy)
	}
	if err := w.Close(); err != nil {
		return nil, nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/optimize", &buf)
	if err != nil {
		return nil, nil, err
	}
	httpReq.Header.Set("Content-Type", w.FormDataContentType())
	c.authorize(httpReq)

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("optimize failed: status=%d body=%s", resp.StatusCode, truncate(string(raw), 512))
	}
	report := &Report{}
	if header := resp.Header.Get("X-Optimize-Report"); header != "" {
		_ = json.Unmarshal([]byte(header), report)
	}
	if report.Status == "" && strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
		if err := json.Unmarshal(raw, report); err != nil {
			return nil, nil, fmt.Errorf("decode optimize response: %w", err)
		}
		return report, nil, nil
	}
	return report, raw, nil
}

func (c *Client) authorize(req *http.Request) {
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
