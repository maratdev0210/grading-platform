package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	PythonLanguage = "python"
	TokensCompare  = "tokens"
)

// TaskVersion is the immutable input used to publish one version of a task.
type TaskVersion struct {
	TaskID               string     `json:"taskId"`
	Version              int        `json:"version"`
	Title                string     `json:"title"`
	Statement            string     `json:"statement"`
	Language             string     `json:"language"`
	CompareMode          string     `json:"compareMode"`
	AcceptingSubmissions bool       `json:"acceptingSubmissions"`
	Limits               Limits     `json:"limits"`
	Tests                []TestCase `json:"tests"`
}

type Limits struct {
	WallTimeMS  int `json:"wallTimeMs"`
	MemoryMiB   int `json:"memoryMiB"`
	OutputBytes int `json:"outputBytes"`
}

type TestCase struct {
	ID             string `json:"id"`
	Input          string `json:"input"`
	ExpectedOutput string `json:"expectedOutput"`
	Required       bool   `json:"required"`
	Visible        bool   `json:"visible"`
}

func DecodeTaskVersion(r io.Reader) (TaskVersion, error) {
	var task TaskVersion
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&task); err != nil {
		return TaskVersion{}, fmt.Errorf("decode task version: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return TaskVersion{}, errors.New("task version must contain one JSON object")
	}
	if err := task.Validate(); err != nil {
		return TaskVersion{}, err
	}
	return task, nil
}

func (t TaskVersion) Validate() error {
	if strings.TrimSpace(t.TaskID) == "" || t.Version < 1 {
		return errors.New("taskId and positive version are required")
	}
	if strings.TrimSpace(t.Title) == "" || strings.TrimSpace(t.Statement) == "" {
		return errors.New("title and statement are required")
	}
	if t.Language != PythonLanguage || t.CompareMode != TokensCompare {
		return errors.New("MVP supports only Python and token comparison")
	}
	if t.Limits.WallTimeMS <= 0 || t.Limits.MemoryMiB <= 0 || t.Limits.OutputBytes <= 0 {
		return errors.New("all resource limits must be positive")
	}
	seen := make(map[string]struct{}, len(t.Tests))
	required := 0
	for _, test := range t.Tests {
		if strings.TrimSpace(test.ID) == "" {
			return errors.New("each test needs an id")
		}
		if _, exists := seen[test.ID]; exists {
			return fmt.Errorf("duplicate test id %q", test.ID)
		}
		seen[test.ID] = struct{}{}
		if test.Required {
			required++
		}
	}
	if required == 0 {
		return errors.New("at least one required test is needed")
	}
	return nil
}
