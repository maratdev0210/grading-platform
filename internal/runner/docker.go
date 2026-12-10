package runner

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/maratdev0210/grading-platform/internal/catalog"
)

// PythonImage is pinned so a queued run uses the same interpreter after a tag moves.
const PythonImage = "python@sha256:758d04216452bb905dc25d2c34792b88c111eb4306b754a4cabb655293fca8a5"

const (
	Passed       = "passed"
	WrongAnswer  = "wrong_answer"
	RuntimeError = "runtime_error"
	TimeLimit    = "time_limit"
	MemoryLimit  = "memory_limit"
	OutputLimit  = "output_limit"
)

type Result struct {
	Outcome    string
	DurationMS int
	Stdout     string
	Stderr     string
}

type DockerRunner struct {
	Image string
}

func NewDockerRunner() *DockerRunner {
	return &DockerRunner{Image: PythonImage}
}

func (r *DockerRunner) ImageDigest() string {
	return r.Image
}

func (r *DockerRunner) RunTest(ctx context.Context, source, input, expected string, limits catalog.Limits) (result Result, err error) {
	if r.Image == "" || len(source) == 0 || len(source) > 65536 ||
		limits.WallTimeMS < 1 || limits.WallTimeMS > 10000 ||
		limits.MemoryMiB < 16 || limits.MemoryMiB > 512 ||
		limits.OutputBytes < 1 || limits.OutputBytes > 1<<20 {
		return Result{}, errors.New("invalid runner configuration")
	}
	directory, err := os.MkdirTemp("", "grading-run-*")
	if err != nil {
		return Result{}, fmt.Errorf("create runner directory: %w", err)
	}
	defer os.RemoveAll(directory)
	script := directory + "/solution.py"
	if err := os.WriteFile(script, []byte(source), 0644); err != nil {
		return Result{}, fmt.Errorf("write solution: %w", err)
	}
	name, err := containerName()
	if err != nil {
		return Result{}, err
	}
	createCtx, stopCreate := context.WithTimeout(ctx, 10*time.Second)
	defer stopCreate()
	memory := strconv.Itoa(limits.MemoryMiB) + "m"
	create := exec.CommandContext(createCtx, "docker", "create",
		"--name", name, "--interactive", "--network=none", "--read-only",
		"--memory="+memory, "--memory-swap="+memory, "--cpus=1", "--pids-limit=64",
		"--cap-drop=ALL", "--security-opt=no-new-privileges", "--user=65534:65534",
		"--ulimit=nofile=64:64", "--tmpfs=/tmp:rw,noexec,nosuid,size=16m",
		"--mount", "type=bind,src="+script+",dst=/solution.py,readonly",
		"--workdir=/tmp", "--env=PYTHONDONTWRITEBYTECODE=1",
		r.Image, "python", "-I", "-B", "/solution.py")
	if output, err := create.CombinedOutput(); err != nil {
		return Result{}, fmt.Errorf("create isolated container: %w: %s", err, strings.TrimSpace(string(output)))
	}
	defer func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if output, cleanupErr := exec.CommandContext(cleanupCtx, "docker", "rm", "-f", name).CombinedOutput(); cleanupErr != nil {
			err = errors.Join(err, fmt.Errorf("remove isolated container: %w: %s", cleanupErr, strings.TrimSpace(string(output))))
		}
	}()
	runCtx, stopRun := context.WithTimeout(ctx, time.Duration(limits.WallTimeMS)*time.Millisecond+250*time.Millisecond)
	defer stopRun()
	output := &limitedOutput{limit: limits.OutputBytes, cancel: stopRun}
	start := time.Now()
	command := exec.CommandContext(runCtx, "docker", "start", "-a", "-i", name)
	command.Stdin = strings.NewReader(input)
	command.Stdout = streamWriter{output: output, stderr: false}
	command.Stderr = streamWriter{output: output, stderr: true}
	runErr := command.Run()
	result.DurationMS = int(time.Since(start).Milliseconds())
	var exceeded bool
	result.Stdout, result.Stderr, exceeded = output.snapshot()
	if exceeded {
		result.Outcome = OutputLimit
		return result, nil
	}
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		result.Outcome = TimeLimit
		return result, nil
	}
	state, stateErr := containerState(ctx, name)
	if stateErr != nil {
		return Result{}, stateErr
	}
	if state.oomKilled {
		result.Outcome = MemoryLimit
		return result, nil
	}
	if state.status != "exited" {
		return Result{}, fmt.Errorf("container ended in unexpected state %q: %w", state.status, runErr)
	}
	if runErr != nil {
		result.Outcome = RuntimeError
		return result, nil
	}
	if equalTokens([]byte(result.Stdout), []byte(expected)) {
		result.Outcome = Passed
	} else {
		result.Outcome = WrongAnswer
	}
	return result, nil
}

func containerName() (string, error) {
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("create container name: %w", err)
	}
	return "grading-run-" + hex.EncodeToString(random[:]), nil
}

type dockerState struct {
	status    string
	oomKilled bool
}

func containerState(ctx context.Context, name string) (dockerState, error) {
	inspectCtx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	output, err := exec.CommandContext(inspectCtx, "docker", "inspect", "--format", "{{.State.Status}} {{.State.OOMKilled}}", name).CombinedOutput()
	if err != nil {
		return dockerState{}, fmt.Errorf("inspect isolated container: %w: %s", err, strings.TrimSpace(string(output)))
	}
	fields := strings.Fields(string(output))
	if len(fields) != 2 {
		return dockerState{}, fmt.Errorf("invalid Docker state %q", strings.TrimSpace(string(output)))
	}
	return dockerState{status: fields[0], oomKilled: fields[1] == "true"}, nil
}

func equalTokens(actual, expected []byte) bool {
	a := bytes.Fields(actual)
	b := bytes.Fields(expected)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !bytes.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

type limitedOutput struct {
	mu       sync.Mutex
	stdout   bytes.Buffer
	stderr   bytes.Buffer
	limit    int
	written  int
	exceeded bool
	cancel   context.CancelFunc
}

type streamWriter struct {
	output *limitedOutput
	stderr bool
}

func (w streamWriter) Write(data []byte) (int, error) {
	w.output.mu.Lock()
	defer w.output.mu.Unlock()
	remaining := w.output.limit - w.output.written
	if remaining > 0 {
		part := data
		if len(part) > remaining {
			part = part[:remaining]
		}
		if w.stderr {
			_, _ = w.output.stderr.Write(part)
		} else {
			_, _ = w.output.stdout.Write(part)
		}
		w.output.written += len(part)
	}
	if len(data) > remaining {
		w.output.exceeded = true
		w.output.cancel()
	}
	return len(data), nil
}

func (o *limitedOutput) snapshot() (stdout, stderr string, exceeded bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.stdout.String(), o.stderr.String(), o.exceeded
}
