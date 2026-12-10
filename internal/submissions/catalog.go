package submissions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

var (
	ErrTaskNotFound       = errors.New("task version not found")
	ErrCatalogUnavailable = errors.New("catalog unavailable")
)

type TaskStatus struct {
	TaskID               string `json:"taskId"`
	Version              int    `json:"version"`
	Language             string `json:"language"`
	AcceptingSubmissions bool   `json:"acceptingSubmissions"`
}

type Catalog interface {
	FindVersion(context.Context, string, int) (TaskStatus, error)
}

type HTTPCatalog struct {
	baseURL string
	client  *http.Client
}

func NewHTTPCatalog(baseURL string, client *http.Client) (*HTTPCatalog, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "" {
		return nil, errors.New("invalid catalog URL")
	}
	if client == nil {
		return nil, errors.New("catalog HTTP client is required")
	}
	return &HTTPCatalog{baseURL: strings.TrimRight(baseURL, "/"), client: client}, nil
}

func (c *HTTPCatalog) FindVersion(ctx context.Context, taskID string, version int) (TaskStatus, error) {
	endpoint := fmt.Sprintf("%s/api/tasks/%s/versions/%d", c.baseURL, url.PathEscape(taskID), version)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return TaskStatus{}, fmt.Errorf("catalog request: %w", err)
	}
	response, err := c.client.Do(request)
	if err != nil {
		return TaskStatus{}, fmt.Errorf("%w: %v", ErrCatalogUnavailable, err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return TaskStatus{}, ErrTaskNotFound
	}
	if response.StatusCode != http.StatusOK {
		return TaskStatus{}, ErrCatalogUnavailable
	}
	var task TaskStatus
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&task); err != nil ||
		task.TaskID != taskID || task.Version != version {
		return TaskStatus{}, ErrCatalogUnavailable
	}
	return task, nil
}
