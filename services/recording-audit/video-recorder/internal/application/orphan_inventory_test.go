package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
)

type versionInventoryStub struct {
	versions []domain.ObjectVersion
	err      error
}

func (s versionInventoryStub) ListVersions(context.Context, int) ([]domain.ObjectVersion, error) {
	return s.versions, s.err
}

type versionReferencesStub struct {
	referenced map[string]bool
	err        error
}

func (s versionReferencesStub) FindReferencedObjectVersions(_ context.Context, keys []string) (map[domain.ObjectVersionReference]struct{}, error) {
	if s.err != nil {
		return nil, s.err
	}
	out := make(map[domain.ObjectVersionReference]struct{})
	for key := range s.referenced {
		for _, candidate := range keys {
			switch key {
			case candidate + "\x00referenced-v1":
				out[domain.ObjectVersionReference{Key: candidate, VersionID: "referenced-v1"}] = struct{}{}
			case candidate + "\x00":
				out[domain.ObjectVersionReference{Key: candidate}] = struct{}{}
			}
		}
	}
	return out, nil
}

func TestInventoryOrphanVersionsClassifiesExactVersionsWithoutMutation(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	old := now.Add(-48 * time.Hour)
	recent := now.Add(-2 * time.Hour)
	versions := []domain.ObjectVersion{
		{Key: "recordings/v1/a", VersionID: "referenced-v1", LastModified: old, Size: 128},
		{Key: "recordings/v1/a", VersionID: "orphan-v0", LastModified: old, Size: 64},
		{Key: "recordings/v1/b", VersionID: "orphan-recent", LastModified: recent, Size: 32},
		{Key: "recordings/v1/b", VersionID: "delete-marker", LastModified: old, IsDeleteMarker: true},
		{Key: "recordings/v1/legacy", VersionID: "unknown-version", LastModified: old, Size: 48},
	}
	report, err := application.InventoryOrphanVersions(context.Background(),
		versionInventoryStub{versions: versions},
		versionReferencesStub{referenced: map[string]bool{
			"recordings/v1/a\x00referenced-v1": true,
			"recordings/v1/legacy\x00":         true,
		}},
		now, 24*time.Hour, 100)
	if err != nil {
		t.Fatal(err)
	}
	if report.ScannedVersions != 5 || report.Referenced != 1 || len(report.OrphanVersions) != 2 || len(report.DeleteMarkers) != 1 || len(report.LegacyUnversionedKeys) != 1 || report.GracePeriodSeconds != 86400 {
		t.Fatalf("unexpected inventory report: %+v", report)
	}
	if report.OrphanVersions[0].VersionID != "orphan-v0" || !report.OrphanVersions[0].ReviewAfterGrace {
		t.Fatalf("old unreferenced version classification: %+v", report.OrphanVersions[0])
	}
	if report.OrphanVersions[1].VersionID != "orphan-recent" || report.OrphanVersions[1].ReviewAfterGrace {
		t.Fatalf("recent unreferenced version classification: %+v", report.OrphanVersions[1])
	}
	if report.DeleteMarkers[0].VersionID != "delete-marker" || !report.DeleteMarkers[0].DeleteMarker {
		t.Fatalf("delete marker classification: %+v", report.DeleteMarkers[0])
	}
	if report.LegacyUnversionedKeys[0] != "recordings/v1/legacy" {
		t.Fatalf("legacy unversioned key classification: %+v", report.LegacyUnversionedKeys)
	}
}

func TestInventoryOrphanVersionsFailsClosedOnIncompleteInventory(t *testing.T) {
	now := time.Now().UTC()
	listErr := errors.New("S3 pagination failed")
	_, err := application.InventoryOrphanVersions(context.Background(), versionInventoryStub{err: listErr},
		versionReferencesStub{}, now, 24*time.Hour, 10)
	if !errors.Is(err, listErr) {
		t.Fatalf("inventory error = %v, want wrapped listing error", err)
	}
}

func TestInventoryOrphanVersionsFailsClosedOnReferenceLookupError(t *testing.T) {
	now := time.Now().UTC()
	lookupErr := errors.New("PostgreSQL unavailable")
	_, err := application.InventoryOrphanVersions(context.Background(),
		versionInventoryStub{versions: []domain.ObjectVersion{{Key: "recordings/v1/a", VersionID: "v1", LastModified: now.Add(-48 * time.Hour)}}},
		versionReferencesStub{err: lookupErr}, now, 24*time.Hour, 10)
	if !errors.Is(err, lookupErr) {
		t.Fatalf("inventory error = %v, want wrapped reference error", err)
	}
}

func TestInventoryOrphanVersionsRejectsIncompleteS3Records(t *testing.T) {
	now := time.Now().UTC()
	_, err := application.InventoryOrphanVersions(context.Background(),
		versionInventoryStub{versions: []domain.ObjectVersion{{Key: "recordings/v1/missing-version", LastModified: now}}},
		versionReferencesStub{}, now, 24*time.Hour, 10)
	if err == nil {
		t.Fatal("incomplete S3 version record unexpectedly accepted")
	}
}

func TestInventoryOrphanVersionsRejectsUnsafeParameters(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name  string
		grace time.Duration
		limit int
	}{
		{name: "grace too short", grace: time.Hour, limit: 10},
		{name: "zero limit", grace: 24 * time.Hour, limit: 0},
		{name: "limit too high", grace: 24 * time.Hour, limit: application.MaxInventoryVersions + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := application.InventoryOrphanVersions(context.Background(), versionInventoryStub{}, versionReferencesStub{}, now, tc.grace, tc.limit); err == nil {
				t.Fatal("expected unsafe parameters to be rejected")
			}
		})
	}
}
