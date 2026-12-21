package application

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
)

const (
	MinOrphanGracePeriod = 24 * time.Hour
	MaxInventoryVersions = 100000
)

// OrphanVersion is a read-only finding. Eligible means old enough for a separately approved
// retention review; it is deliberately not a deletion instruction.
type OrphanVersion struct {
	Key              string    `json:"key"`
	VersionID        string    `json:"version_id"`
	LastModified     time.Time `json:"last_modified"`
	Size             int64     `json:"size"`
	AgeSeconds       int64     `json:"age_seconds"`
	ReviewAfterGrace bool      `json:"review_after_grace"`
	DeleteMarker     bool      `json:"delete_marker"`
}

type OrphanInventoryReport struct {
	ScannedAt             time.Time       `json:"scanned_at"`
	ScannedVersions       int             `json:"scanned_versions"`
	Referenced            int             `json:"referenced_versions"`
	OrphanVersions        []OrphanVersion `json:"orphan_versions"`
	DeleteMarkers         []OrphanVersion `json:"delete_markers"`
	LegacyUnversionedKeys []string        `json:"legacy_unversioned_keys"`
	GracePeriodSeconds    int64           `json:"grace_period_seconds"`
}

// InventoryOrphanVersions compares a complete version-aware S3 listing against exact
// PostgreSQL (ObjectKey, VersionId) references. It never mutates S3 or PostgreSQL.
func InventoryOrphanVersions(ctx context.Context, objects domain.ObjectVersionInventory, refs domain.ObjectVersionReferences, now time.Time, grace time.Duration, limit int) (OrphanInventoryReport, error) {
	if objects == nil || refs == nil || now.IsZero() || grace < MinOrphanGracePeriod || limit < 1 || limit > MaxInventoryVersions {
		return OrphanInventoryReport{}, errors.New("invalid orphan inventory dependencies, clock, grace period, or limit")
	}
	versions, err := objects.ListVersions(ctx, limit)
	if err != nil {
		return OrphanInventoryReport{}, fmt.Errorf("listing recording object versions: %w", err)
	}
	report := OrphanInventoryReport{
		ScannedAt: now.UTC(), ScannedVersions: len(versions),
		OrphanVersions: make([]OrphanVersion, 0), DeleteMarkers: make([]OrphanVersion, 0),
		LegacyUnversionedKeys: make([]string, 0), GracePeriodSeconds: int64(grace / time.Second),
	}
	keys := make([]string, 0, len(versions))
	seenKeys := make(map[string]struct{}, len(versions))
	for _, version := range versions {
		if version.Key == "" || version.VersionID == "" || version.LastModified.IsZero() || version.Size < 0 {
			return OrphanInventoryReport{}, errors.New("S3 inventory contains an incomplete version record")
		}
		if !version.IsDeleteMarker {
			if _, exists := seenKeys[version.Key]; !exists {
				seenKeys[version.Key] = struct{}{}
				keys = append(keys, version.Key)
			}
		}
	}
	referenced, err := refs.FindReferencedObjectVersions(ctx, keys)
	if err != nil {
		return OrphanInventoryReport{}, fmt.Errorf("resolving PostgreSQL references for S3 object versions: %w", err)
	}
	legacyKeys := make(map[string]struct{})
	for _, version := range versions {
		// Delete markers are metadata, not ciphertext versions; report them for visibility
		// without treating them as object payloads or attempting to resolve a SQL reference.
		if version.IsDeleteMarker {
			report.DeleteMarkers = append(report.DeleteMarkers, OrphanVersion{
				Key: version.Key, VersionID: version.VersionID, LastModified: version.LastModified.UTC(),
				AgeSeconds: int64(now.Sub(version.LastModified) / time.Second), DeleteMarker: true,
			})
			continue
		}
		if _, legacy := referenced[domain.ObjectVersionReference{Key: version.Key}]; legacy {
			// Legacy rows without a VersionId still own the key, but we cannot prove
			// which retained version they refer to. Never misclassify those versions
			// as orphan candidates.
			legacyKeys[version.Key] = struct{}{}
			continue
		}
		if _, exists := referenced[domain.ObjectVersionReference{Key: version.Key, VersionID: version.VersionID}]; exists {
			report.Referenced++
			continue
		}
		age := now.Sub(version.LastModified)
		report.OrphanVersions = append(report.OrphanVersions, OrphanVersion{
			Key: version.Key, VersionID: version.VersionID, LastModified: version.LastModified.UTC(),
			Size: version.Size, AgeSeconds: int64(age / time.Second), ReviewAfterGrace: age >= grace,
		})
	}
	for key := range legacyKeys {
		report.LegacyUnversionedKeys = append(report.LegacyUnversionedKeys, key)
	}
	sort.Strings(report.LegacyUnversionedKeys)
	if err := ctx.Err(); err != nil {
		return OrphanInventoryReport{}, err
	}
	return report, nil
}
