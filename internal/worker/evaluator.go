package worker

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/maratdev0210/grading-platform/internal/catalog"
	"github.com/maratdev0210/grading-platform/internal/runner"
)

const runLease = 60 * time.Second

type RunStore interface {
	ClaimRun(context.Context, string, time.Duration) (ClaimedRun, error)
	RenewLease(context.Context, string, string, time.Duration) error
	ReleaseRun(context.Context, string, string) error
	FailRun(context.Context, string, string) error
	FinishRun(context.Context, string, string, FinalResult) error
}

type TestRunner interface {
	RunTest(context.Context, string, string, string, catalog.Limits) (runner.Result, error)
	ImageDigest() string
}

type Evaluator struct {
	store    RunStore
	packages PackageSource
	runner   TestRunner
}

func NewEvaluator(store RunStore, packages PackageSource, testRunner TestRunner) *Evaluator {
	return &Evaluator{store: store, packages: packages, runner: testRunner}
}

func (e *Evaluator) Evaluate(ctx context.Context, runID string) (returnErr error) {
	claim, err := e.store.ClaimRun(ctx, runID, runLease)
	if err != nil {
		return err
	}
	defer func() {
		if returnErr == nil {
			return
		}
		cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := e.store.ReleaseRun(cleanupCtx, runID, claim.LeaseToken); err != nil && !errors.Is(err, ErrLeaseLost) {
			returnErr = errors.Join(returnErr, fmt.Errorf("release failed run: %w", err))
		}
	}()
	failPermanently := func(cause error) error {
		if err := e.store.FailRun(ctx, runID, claim.LeaseToken); err != nil {
			return fmt.Errorf("record technical failure after %v: %w", cause, err)
		}
		log.Printf("evaluation run %s ended with technical error: %v", runID, cause)
		return nil
	}
	if claim.Language != catalog.PythonLanguage {
		return failPermanently(errors.New("unsupported submission language"))
	}
	pkg, err := e.packages.Fetch(ctx, claim.TaskID, claim.TaskVersion)
	if err != nil {
		if errors.Is(err, ErrPackageInvalid) || errors.Is(err, ErrPackageNotFound) {
			return failPermanently(err)
		}
		return fmt.Errorf("load evaluation package: %w", err)
	}
	if err := validatePackage(pkg, claim.TaskID, claim.TaskVersion); err != nil {
		return failPermanently(err)
	}
	results := make([]TestResult, 0, len(pkg.Tests))
	verdict := "accepted"
	for index, test := range pkg.Tests {
		if err := e.store.RenewLease(ctx, runID, claim.LeaseToken, runLease); err != nil {
			return fmt.Errorf("renew evaluation lease: %w", err)
		}
		outcome, err := e.runner.RunTest(ctx, claim.Source, test.Input, test.ExpectedOutput, pkg.Limits)
		if err != nil {
			return fmt.Errorf("run test %q: %w", test.ID, err)
		}
		if !validOutcome(outcome.Outcome) || outcome.Outcome == "not_run" {
			return failPermanently(fmt.Errorf("runner returned invalid outcome %q", outcome.Outcome))
		}
		results = append(results, TestResult{Index: index, ID: test.ID,
			Outcome: outcome.Outcome, DurationMS: outcome.DurationMS})
		if test.Required && verdict == "accepted" && outcome.Outcome != runner.Passed {
			verdict = outcome.Outcome
		}
	}
	if err := e.store.FinishRun(ctx, runID, claim.LeaseToken, FinalResult{
		Verdict: verdict, Score: verdict == "accepted", PackageSHA256: pkg.SHA256,
		ImageDigest: e.runner.ImageDigest(), Tests: results,
	}); err != nil {
		return fmt.Errorf("finish evaluation: %w", err)
	}
	return nil
}
