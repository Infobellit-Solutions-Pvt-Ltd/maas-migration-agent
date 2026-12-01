package handlers_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/handlers"
	"github.com/abdul-manaf-2/maas-lite/middlewares"
	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/labstack/echo/v5"
)

type outputHandlerRepo struct {
	workflowHandlerRepo
	job *string
}

func (r outputHandlerRepo) Get(context.Context, string) (models.MigrationDetail, error) {
	return models.MigrationDetail{JobID: r.job, SourceFriendlyName: "source", Status: models.MigrationFailed}, nil
}

type outputReader struct {
	calls int
	err   error
	wait  bool
}

func (r *outputReader) FetchMigrationOutput(ctx context.Context, job uint64, source string) (models.MigrationOutput, error) {
	r.calls++
	if job != 42 || source != "source" {
		return models.MigrationOutput{}, errors.New("wrong remote identity")
	}
	if r.wait {
		<-ctx.Done()
		return models.MigrationOutput{}, ctx.Err()
	}
	return models.MigrationOutput{JobID: job, FetchedAt: time.Now().UTC(), Items: []models.MigrationOutputEntry{}}, r.err
}
func TestMigrationOutputRouteBoundsAndProtection(t *testing.T) {
	id := "00000000-0000-4000-8000-000000008801"
	job := "42"
	for _, tc := range []struct {
		name           string
		token          bool
		path           string
		job            *string
		disabled, wait bool
		err            error
		want, calls    int
	}{
		{name: "protected", path: id, job: &job, want: 401},
		{name: "failed job output", token: true, path: id, job: &job, want: 200, calls: 1},
		{name: "invalid id", token: true, path: "invalid", job: &job, want: 400},
		{name: "unconfirmed", token: true, path: id, want: 409},
		{name: "disabled", token: true, path: id, job: &job, disabled: true, want: 503},
		{name: "sanitized upstream", token: true, path: id, job: &job, err: errors.New("private upstream response"), want: 502, calls: 1},
		{name: "deadline", token: true, path: id, job: &job, wait: true, want: 504, calls: 1},
		{name: "no arbitrary job id", token: true, path: id, job: &job, want: 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &outputReader{err: tc.err, wait: tc.wait}
			deps := services.MigrationWorkflowDependencies{Store: outputHandlerRepo{job: tc.job}, Clouds: workflowHandlerCloud{}, OperationTimeout: 10 * time.Millisecond}
			if !tc.disabled {
				deps.Output = reader
			}
			service, err := services.NewMigrationWorkflowService(deps)
			if err != nil {
				t.Fatal(err)
			}
			e := echo.New()
			handlers.NewMigrationWorkflowHandler(service).Register(e.Group("/api/v1", middlewares.JWT(workflowToken{})))
			path := "/api/v1/migrations/" + tc.path + "/output"
			if tc.name == "no arbitrary job id" {
				path += "?job_id=99"
			}
			req := httptest.NewRequest("GET", path, nil)
			if tc.token {
				req.Header.Set("Authorization", "Bearer valid")
			}
			result := httptest.NewRecorder()
			e.ServeHTTP(result, req)
			if result.Code != tc.want || reader.calls != tc.calls {
				t.Fatalf("status %d calls %d: %s", result.Code, reader.calls, result.Body)
			}
			if strings.Contains(result.Body.String(), "private upstream") {
				t.Fatal("unsafe error exposed")
			}
			if tc.want != 401 && result.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("missing no-store")
			}
		})
	}
}
