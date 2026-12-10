package worker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/maratdev0210/grading-platform/internal/catalog"
)

var (
	ErrPackageNotFound = errors.New("evaluation package not found")
	ErrPackageInvalid  = errors.New("invalid evaluation package")
)

type PackageSource interface {
	Fetch(context.Context, string, int) (catalog.HashedEvaluationPackage, error)
}

type HTTPPackageSource struct {
	baseURL string
	token   string
	client  *http.Client
}

func NewHTTPPackageSource(baseURL, token string, client *http.Client) (*HTTPPackageSource, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
		parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" ||
		len(token) < 32 || client == nil {
		return nil, errors.New("invalid internal catalog configuration")
	}
	return &HTTPPackageSource{baseURL: baseURL, token: token, client: client}, nil
}

func (s *HTTPPackageSource) Fetch(ctx context.Context, taskID string, version int) (catalog.HashedEvaluationPackage, error) {
	endpoint := fmt.Sprintf("%s/internal/tasks/%s/versions/%d", s.baseURL, url.PathEscape(taskID), version)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return catalog.HashedEvaluationPackage{}, fmt.Errorf("build catalog request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+s.token)
	response, err := s.client.Do(request)
	if err != nil {
		return catalog.HashedEvaluationPackage{}, fmt.Errorf("fetch evaluation package: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return catalog.HashedEvaluationPackage{}, ErrPackageNotFound
	}
	if response.StatusCode != http.StatusOK {
		return catalog.HashedEvaluationPackage{}, fmt.Errorf("catalog returned status %d", response.StatusCode)
	}
	const maxPackageBytes = 8 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maxPackageBytes+1))
	if err != nil {
		return catalog.HashedEvaluationPackage{}, fmt.Errorf("read evaluation package: %w", err)
	}
	if len(body) > maxPackageBytes {
		return catalog.HashedEvaluationPackage{}, ErrPackageInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var pkg catalog.HashedEvaluationPackage
	if err := decoder.Decode(&pkg); err != nil {
		return catalog.HashedEvaluationPackage{}, fmt.Errorf("%w: %v", ErrPackageInvalid, err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return catalog.HashedEvaluationPackage{}, ErrPackageInvalid
	}
	if err := validatePackage(pkg, taskID, version); err != nil {
		return catalog.HashedEvaluationPackage{}, err
	}
	return pkg, nil
}

func validatePackage(pkg catalog.HashedEvaluationPackage, taskID string, version int) error {
	if pkg.TaskID != taskID || pkg.Version != version || pkg.Language != catalog.PythonLanguage ||
		pkg.CompareMode != catalog.TokensCompare || len(pkg.Tests) == 0 ||
		pkg.Limits.WallTimeMS < 1 || pkg.Limits.WallTimeMS > 10000 ||
		pkg.Limits.MemoryMiB < 16 || pkg.Limits.MemoryMiB > 512 ||
		pkg.Limits.OutputBytes < 1 || pkg.Limits.OutputBytes > 1<<20 {
		return ErrPackageInvalid
	}
	seen := make(map[string]bool, len(pkg.Tests))
	required := 0
	for _, test := range pkg.Tests {
		if strings.TrimSpace(test.ID) == "" || seen[test.ID] {
			return ErrPackageInvalid
		}
		seen[test.ID] = true
		if test.Required {
			required++
		}
	}
	if required == 0 {
		return ErrPackageInvalid
	}
	encoded, err := json.Marshal(pkg.EvaluationPackage)
	if err != nil {
		return ErrPackageInvalid
	}
	sum := sha256.Sum256(encoded)
	if pkg.SHA256 != hex.EncodeToString(sum[:]) {
		return ErrPackageInvalid
	}
	return nil
}
