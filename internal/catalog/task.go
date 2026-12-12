package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	PythonLanguage = "python"
	TokensCompare  = "tokens"
)

// TaskVersion is the immutable input used to publish one version of a task.
type TaskVersion struct {
	TaskID               string     `json:"taskId" yaml:"taskId"`
	Version              int        `json:"version" yaml:"version"`
	Title                string     `json:"title" yaml:"title"`
	Statement            string     `json:"statement" yaml:"statement"`
	Language             string     `json:"language" yaml:"language"`
	CompareMode          string     `json:"compareMode" yaml:"compareMode"`
	AcceptingSubmissions bool       `json:"acceptingSubmissions" yaml:"acceptingSubmissions"`
	Limits               Limits     `json:"limits" yaml:"limits"`
	Tests                []TestCase `json:"tests" yaml:"tests"`
}

type Limits struct {
	WallTimeMS  int `json:"wallTimeMs" yaml:"wallTimeMs"`
	MemoryMiB   int `json:"memoryMiB" yaml:"memoryMiB"`
	OutputBytes int `json:"outputBytes" yaml:"outputBytes"`
}

type TestCase struct {
	ID             string `json:"id" yaml:"id"`
	Input          string `json:"input" yaml:"input"`
	ExpectedOutput string `json:"expectedOutput" yaml:"expectedOutput"`
	Required       bool   `json:"required" yaml:"required"`
	Visible        bool   `json:"visible" yaml:"visible"`
}

func DecodeTaskVersion(r io.Reader) (TaskVersion, error) {
	source, err := io.ReadAll(r)
	if err != nil {
		return TaskVersion{}, fmt.Errorf("read task version: %w", err)
	}
	source = bytes.TrimSpace(source)
	var task TaskVersion
	if len(source) > 0 && (source[0] == '{' || source[0] == '[') {
		decoder := json.NewDecoder(bytes.NewReader(source))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&task); err != nil {
			return TaskVersion{}, fmt.Errorf("decode JSON task version: %w", err)
		}
		if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
			return TaskVersion{}, errors.New("task version must contain one JSON object")
		}
	} else {
		decoder := yaml.NewDecoder(bytes.NewReader(source))
		decoder.KnownFields(true)
		if err := decoder.Decode(&task); err != nil {
			return TaskVersion{}, fmt.Errorf("decode YAML task version: %w", err)
		}
		if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
			return TaskVersion{}, errors.New("task version must contain one YAML document")
		}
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
