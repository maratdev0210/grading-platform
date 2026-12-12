package catalog

import (
	"os"
	"strings"
	"testing"
)

func TestSeedTaskVersion(t *testing.T) {
	file, err := os.Open("../../fixtures/tasks/max-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	task, err := DecodeTaskVersion(file)
	if err != nil {
		t.Fatal(err)
	}
	if task.TaskID != "maximum" || task.Version != 1 || len(task.Tests) != 6 {
		t.Fatalf("unexpected seed task: %+v", task)
	}
}

func TestTaskVersionRejectsInvalidTests(t *testing.T) {
	base := TaskVersion{
		TaskID: "maximum", Version: 1, Title: "Maximum", Statement: "Find maximum",
		Language: PythonLanguage, CompareMode: TokensCompare,
		Limits: Limits{WallTimeMS: 1000, MemoryMiB: 128, OutputBytes: 65536},
		Tests:  []TestCase{{ID: "one", Required: true}},
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("valid task rejected: %v", err)
	}

	withoutRequired := base
	withoutRequired.Tests = []TestCase{{ID: "one"}}
	if err := withoutRequired.Validate(); err == nil {
		t.Fatal("task without a required test was accepted")
	}

	duplicate := base
	duplicate.Tests = []TestCase{{ID: "one", Required: true}, {ID: "one"}}
	if err := duplicate.Validate(); err == nil {
		t.Fatal("duplicate test ids were accepted")
	}
}

func TestDecodeTaskVersionRejectsUnknownFields(t *testing.T) {
	input := `{"taskId":"maximum","version":1,"unexpected":true}`
	if _, err := DecodeTaskVersion(strings.NewReader(input)); err == nil {
		t.Fatal("unknown field was accepted")
	}
}

func TestDecodeYAMLTaskVersion(t *testing.T) {
	input := `taskId: maximum
version: 2
title: Maximum
statement: Find the maximum
language: python
compareMode: tokens
acceptingSubmissions: true
limits:
  wallTimeMs: 1000
  memoryMiB: 128
  outputBytes: 65536
tests:
  - id: sample
    input: "1\n7\n"
    expectedOutput: "7\n"
    required: true
    visible: true
`
	task, err := DecodeTaskVersion(strings.NewReader(input))
	if err != nil || task.TaskID != "maximum" || task.Version != 2 || len(task.Tests) != 1 || task.Tests[0].Input != "1\n7\n" {
		t.Fatalf("YAML task: %+v, error=%v", task, err)
	}
	for _, invalid := range []string{
		strings.Replace(input, "required: true", "required: false", 1),
		strings.Replace(input, "visible: true", "unexpected: true", 1),
		input + "---\ntaskId: another\n",
	} {
		if _, err := DecodeTaskVersion(strings.NewReader(invalid)); err == nil {
			t.Fatalf("invalid YAML task accepted: %q", invalid)
		}
	}
}
