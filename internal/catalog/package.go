package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// EvaluationPackage contains only the immutable inputs needed by a worker.
type EvaluationPackage struct {
	TaskID      string     `json:"taskId"`
	Version     int        `json:"version"`
	Language    string     `json:"language"`
	CompareMode string     `json:"compareMode"`
	Limits      Limits     `json:"limits"`
	Tests       []TestCase `json:"tests"`
}

type HashedEvaluationPackage struct {
	EvaluationPackage
	SHA256 string `json:"sha256"`
}

func NewEvaluationPackage(task TaskVersion) (HashedEvaluationPackage, error) {
	pkg := EvaluationPackage{
		TaskID: task.TaskID, Version: task.Version, Language: task.Language,
		CompareMode: task.CompareMode, Limits: task.Limits, Tests: task.Tests,
	}
	encoded, err := json.Marshal(pkg)
	if err != nil {
		return HashedEvaluationPackage{}, err
	}
	sum := sha256.Sum256(encoded)
	return HashedEvaluationPackage{EvaluationPackage: pkg, SHA256: hex.EncodeToString(sum[:])}, nil
}
