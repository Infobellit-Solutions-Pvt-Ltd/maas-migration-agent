package services

import (
	"context"
	"errors"
	"github.com/abdul-manaf-2/maas-lite/models"
	"testing"
	"time"
)

type fixtureMigrationProgress struct {
	err   error
	calls int
}

func (f *fixtureMigrationProgress) ReadProgress(_ context.Context, id uint64, source, target string) (models.MigrationCLIProgress, error) {
	f.calls++
	if id != 28609 || source != "source" || target != "target" {
		return models.MigrationCLIProgress{}, errors.New("persisted identity not passed")
	}
	now := time.Now().UTC()
	return models.MigrationCLIProgress{Availability: "available", ReadAt: &now, Activity: "Transferring data", Stages: []models.MigrationLogStage{}, Volumes: []models.MigrationVolumeProgress{}}, f.err
}
func TestReadCLIProgressPreservesStatusAndStaleEvidence(t *testing.T) {
	now := time.Now().UTC()
	percent := 19.0
	original := &models.MigrationCLIProgress{ReadAt: &now, Availability: "available", Volumes: []models.MigrationVolumeProgress{{Volume: "/dev/xvda", Percent: &percent}}}
	item := models.MigrationDetail{SourceFriendlyName: "source", TargetName: "target"}
	for _, failure := range []error{nil, context.DeadlineExceeded, errors.New("private stderr secret")} {
		reader := &fixtureMigrationProgress{err: failure}
		service := &MigrationWorkflowService{deps: MigrationWorkflowDependencies{Progress: reader}}
		observation := models.MigrationObservation{Status: models.MigrationFailed, Error: "confirmed API failure", CLIProgress: original}
		service.readCLIProgress(t.Context(), 28609, item, &observation)
		if reader.calls != 1 || observation.Status != models.MigrationFailed || observation.Error != "confirmed API failure" {
			t.Fatal("CLI changed API terminal evidence")
		}
		if failure != nil && (observation.CLIProgress.Availability != "stale" || *observation.CLIProgress.Volumes[0].Percent != 19 || observation.CLIProgress.ReadAt != &now) {
			t.Fatal("stale progress was discarded")
		}
		if failure == nil && observation.CLIProgress.Availability != "available" {
			t.Fatal("successful read unavailable")
		}
		if original.Availability != "available" {
			t.Fatal("prior observation mutated")
		}
	}
	observation := models.MigrationObservation{}
	(&MigrationWorkflowService{}).readCLIProgress(t.Context(), 28609, item, &observation)
	if observation.CLIProgress.Availability != "unavailable" || observation.CLIProgress.ReadAt != nil {
		t.Fatal("missing CLI misrepresented")
	}
}
