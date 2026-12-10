package runner

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/maratdev0210/grading-platform/internal/catalog"
)

func TestTokenComparison(t *testing.T) {
	if !equalTokens([]byte("  7\n"), []byte("7\n")) {
		t.Fatal("equivalent token output was rejected")
	}
	if equalTokens([]byte("7 8"), []byte("7")) || equalTokens([]byte("07"), []byte("7")) {
		t.Fatal("different token output was accepted")
	}
}

func TestRunnerRejectsExcessiveLimitsBeforeDocker(t *testing.T) {
	_, err := NewDockerRunner().RunTest(context.Background(), "print(1)", "", "1",
		catalog.Limits{WallTimeMS: 1000, MemoryMiB: 1024, OutputBytes: 4096})
	if err == nil {
		t.Fatal("runner accepted a memory limit above its host safety cap")
	}
}

func TestDockerRunnerOutcomes(t *testing.T) {
	if os.Getenv("RUNNER_TEST_DOCKER") != "1" {
		t.Skip("set RUNNER_TEST_DOCKER=1 after pulling the pinned Python image")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runner := NewDockerRunner()
	limits := catalog.Limits{WallTimeMS: 1000, MemoryMiB: 128, OutputBytes: 4096}
	tests := []struct {
		name     string
		source   string
		input    string
		expected string
		limits   catalog.Limits
		outcome  string
	}{
		{name: "passed", source: "n=int(input())\nprint(max(map(int,input().split())))\n", input: "3\n2 7 4\n", expected: "7\n", limits: limits, outcome: Passed},
		{name: "wrong answer", source: "print(0)\n", expected: "7\n", limits: limits, outcome: WrongAnswer},
		{name: "runtime error", source: "raise RuntimeError('boom')\n", limits: limits, outcome: RuntimeError},
		{name: "read only root", source: "open('/forbidden', 'w').write('x')\n", limits: limits, outcome: RuntimeError},
		{name: "time limit", source: "while True: pass\n", limits: catalog.Limits{WallTimeMS: 100, MemoryMiB: 128, OutputBytes: 4096}, outcome: TimeLimit},
		{name: "memory limit", source: "chunks=[bytearray(1024*1024) for _ in range(512)]\nprint(len(chunks))\n", limits: catalog.Limits{WallTimeMS: 3000, MemoryMiB: 128, OutputBytes: 4096}, outcome: MemoryLimit},
		{name: "output limit", source: "print('x'*10000)\n", limits: catalog.Limits{WallTimeMS: 1000, MemoryMiB: 128, OutputBytes: 100}, outcome: OutputLimit},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := runner.RunTest(ctx, test.source, test.input, test.expected, test.limits)
			if err != nil || result.Outcome != test.outcome {
				t.Fatalf("outcome=%q, stdout=%q, stderr=%q, error=%v", result.Outcome, result.Stdout, result.Stderr, err)
			}
		})
	}
}
