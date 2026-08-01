package categorydata

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

const (
	IndexSchemaVersion = 1
	MaxIndexBytes      = 256 << 20
	metaBucketName     = "meta"
	suffixBucketName   = "suffixes"
	categoryKeyPrefix  = "category_count:"
)

type BuildReport struct {
	DatasetVersion string         `json:"dataset_version"`
	ManifestSHA256 string         `json:"manifest_sha256"`
	SuffixCount    int            `json:"suffix_count"`
	CategoryCounts map[string]int `json:"category_counts"`
}

type Index struct {
	db       *bolt.DB
	manifest Manifest
	raw      []byte
}

func BuildIndex(ctx context.Context, manifestPath, outputPath string, options FeedSourceOptions) (BuildReport, error) {
	manifest, rawManifest, err := ReadManifest(manifestPath)
	if err != nil {
		return BuildReport{}, err
	}
	if err := ValidateManifest(manifest); err != nil {
		return BuildReport{}, err
	}

	if err := os.MkdirAll(filepath.Dir(outputPath), 0755); err != nil {
		return BuildReport{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(outputPath), ".category-index-*.db")
	if err != nil {
		return BuildReport{}, err
	}
	tmpPath := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return BuildReport{}, err
	}
	defer func() { _ = os.Remove(tmpPath) }()

	db, err := bolt.Open(tmpPath, 0600, &bolt.Options{Timeout: 5 * time.Second})
	if err != nil {
		return BuildReport{}, err
	}
	writeErr := db.Update(func(tx *bolt.Tx) error {
		meta, err := tx.CreateBucket([]byte(metaBucketName))
		if err != nil {
			return err
		}
		if _, err := tx.CreateBucket([]byte(suffixBucketName)); err != nil {
			return err
		}
		if err := meta.Put([]byte("schema_version"), []byte(strconv.Itoa(IndexSchemaVersion))); err != nil {
			return err
		}
		if err := meta.Put([]byte("manifest_sha256"), []byte(ManifestSHA256(rawManifest))); err != nil {
			return err
		}
		if err := meta.Put([]byte("dataset_version"), []byte(manifest.DatasetVersion)); err != nil {
			return err
		}
		return meta.Put([]byte("upstream_revision"), []byte(manifest.UpstreamRevision))
	})
	if writeErr != nil {
		_ = db.Close()
		return BuildReport{}, writeErr
	}

	categoryCounts := make(map[string]int, len(manifest.Categories))
	for _, entry := range manifest.Categories {
		data, err := readFeed(ctx, entry, options)
		if err != nil {
			_ = db.Close()
			return BuildReport{}, err
		}
		if actual := sha256Bytes(data); actual != entry.SHA256 {
			_ = db.Close()
			return BuildReport{}, fmt.Errorf("category %s SHA-256 mismatch: got %s want %s", entry.ID, actual, entry.SHA256)
		}
		count, err := writeCategoryFeed(db, bytes.NewReader(data), entry)
		if err != nil {
			_ = db.Close()
			return BuildReport{}, fmt.Errorf("parse %s: %w", entry.ID, err)
		}
		if count != entry.DomainCount {
			_ = db.Close()
			return BuildReport{}, fmt.Errorf("category %s normalized count mismatch: got %d want %d", entry.ID, count, entry.DomainCount)
		}
		categoryCounts[entry.ID] = count
	}

	suffixCount := 0
	writeErr = db.Update(func(tx *bolt.Tx) error {
		meta := tx.Bucket([]byte(metaBucketName))
		suffixesBucket := tx.Bucket([]byte(suffixBucketName))
		if meta == nil || suffixesBucket == nil {
			return errors.New("category index is missing required buckets")
		}
		suffixCount = suffixesBucket.Stats().KeyN
		if err := meta.Put([]byte("suffix_count"), []byte(strconv.Itoa(suffixCount))); err != nil {
			return err
		}
		for _, entry := range manifest.Categories {
			if err := meta.Put([]byte(categoryKeyPrefix+entry.ID), []byte(strconv.Itoa(categoryCounts[entry.ID]))); err != nil {
				return err
			}
		}
		return nil
	})
	if writeErr != nil {
		_ = db.Close()
		return BuildReport{}, writeErr
	}
	if err := db.Sync(); err != nil {
		_ = db.Close()
		return BuildReport{}, err
	}
	if err := db.Close(); err != nil {
		return BuildReport{}, err
	}
	compacted, err := os.CreateTemp(filepath.Dir(outputPath), ".category-index-compact-*.db")
	if err != nil {
		return BuildReport{}, err
	}
	compactedPath := compacted.Name()
	if err := compacted.Close(); err != nil {
		_ = os.Remove(compactedPath)
		return BuildReport{}, err
	}
	if err := os.Remove(compactedPath); err != nil {
		return BuildReport{}, err
	}
	defer func() { _ = os.Remove(compactedPath) }()
	source, err := bolt.Open(tmpPath, 0444, &bolt.Options{ReadOnly: true})
	if err != nil {
		return BuildReport{}, err
	}
	destination, err := bolt.Open(compactedPath, 0600, nil)
	if err != nil {
		_ = source.Close()
		return BuildReport{}, err
	}
	compactErr := bolt.Compact(destination, source, 64<<20)
	closeDestinationErr := destination.Close()
	closeSourceErr := source.Close()
	if compactErr != nil {
		return BuildReport{}, compactErr
	}
	if closeDestinationErr != nil {
		return BuildReport{}, closeDestinationErr
	}
	if closeSourceErr != nil {
		return BuildReport{}, closeSourceErr
	}
	info, err := os.Stat(compactedPath)
	if err != nil {
		return BuildReport{}, err
	}
	if info.Size() > MaxIndexBytes {
		return BuildReport{}, fmt.Errorf("compacted category index is %d bytes; limit is %d", info.Size(), MaxIndexBytes)
	}
	if err := os.Chmod(compactedPath, 0444); err != nil {
		return BuildReport{}, err
	}
	if err := os.Remove(outputPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return BuildReport{}, err
	}
	if err := os.Rename(compactedPath, outputPath); err != nil {
		return BuildReport{}, err
	}
	return BuildReport{
		DatasetVersion: manifest.DatasetVersion,
		ManifestSHA256: ManifestSHA256(rawManifest),
		SuffixCount:    suffixCount,
		CategoryCounts: categoryCounts,
	}, nil
}

const indexWriteBatchSize = 50_000

func writeCategoryFeed(db *bolt.DB, reader io.Reader, entry ManifestCategory) (int, error) {
	count := 0
	batch := make([]string, 0, indexWriteBatchSize)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := db.Update(func(tx *bolt.Tx) error {
			bucket := tx.Bucket([]byte(suffixBucketName))
			if bucket == nil {
				return errors.New("category index suffix bucket is unavailable")
			}
			for _, domain := range batch {
				value, added, err := addCategoryID(bucket.Get([]byte(domain)), entry.ID)
				if err != nil {
					return err
				}
				if !added {
					continue
				}
				if err := bucket.Put([]byte(domain), value); err != nil {
					return err
				}
				count++
			}
			return nil
		})
		batch = batch[:0]
		return err
	}
	err := forEachFeedDomain(reader, entry.Format, func(domain string) error {
		batch = append(batch, domain)
		if len(batch) == cap(batch) {
			return flush()
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if err := flush(); err != nil {
		return 0, err
	}
	return count, nil
}

func addCategoryID(existing []byte, categoryID string) ([]byte, bool, error) {
	if !KnownCategory(categoryID) {
		return nil, false, fmt.Errorf("unknown category %q", categoryID)
	}
	if len(existing) == 0 {
		return []byte(categoryID), true, nil
	}
	ids, err := decodeCategoryIDs(existing)
	if err != nil {
		return nil, false, err
	}
	for _, id := range ids {
		if id == categoryID {
			return nil, false, nil
		}
	}
	ids = append(ids, categoryID)
	sort.Strings(ids)
	return []byte(strings.Join(ids, "\x00")), true, nil
}

func OpenIndex(indexPath, manifestPath string) (*Index, error) {
	manifest, rawManifest, err := ReadManifest(manifestPath)
	if err != nil {
		return nil, err
	}
	if err := ValidateManifest(manifest); err != nil {
		return nil, err
	}
	if _, err := os.Stat(indexPath); err != nil {
		return nil, fmt.Errorf("category index unavailable: %w", err)
	}
	db, err := bolt.Open(indexPath, 0444, &bolt.Options{ReadOnly: true, Timeout: 5 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("open category index: %w", err)
	}
	index := &Index{db: db, manifest: manifest, raw: append([]byte(nil), rawManifest...)}
	if err := index.validate(rawManifest); err != nil {
		_ = db.Close()
		return nil, err
	}
	return index, nil
}

func (index *Index) Close() error {
	if index == nil || index.db == nil {
		return nil
	}
	return index.db.Close()
}

func (index *Index) Manifest() Manifest {
	if index == nil {
		return Manifest{}
	}
	return index.manifest
}

func (index *Index) Validate() error {
	if index == nil || index.db == nil {
		return errors.New("category index is unavailable")
	}
	if len(index.raw) == 0 {
		return errors.New("category manifest bytes are unavailable")
	}
	return index.validate(index.raw)
}

// ValidateMetadata checks the immutable identity and schema markers used by
// health checks without rescanning every suffix entry on each probe.
func (index *Index) ValidateMetadata() error {
	if index == nil || index.db == nil {
		return errors.New("category index is unavailable")
	}
	if len(index.raw) == 0 {
		return errors.New("category manifest bytes are unavailable")
	}
	return index.validateMetadata(index.raw)
}

func (index *Index) validateMetadata(rawManifest []byte) error {
	return index.db.View(func(tx *bolt.Tx) error {
		meta := tx.Bucket([]byte(metaBucketName))
		suffixesBucket := tx.Bucket([]byte(suffixBucketName))
		if meta == nil || suffixesBucket == nil {
			return errors.New("category index is missing required buckets")
		}
		if got := string(meta.Get([]byte("schema_version"))); got != strconv.Itoa(IndexSchemaVersion) {
			return fmt.Errorf("category index schema mismatch: %q", got)
		}
		if got := string(meta.Get([]byte("manifest_sha256"))); got != ManifestSHA256(rawManifest) {
			return errors.New("category index manifest hash mismatch")
		}
		if got := string(meta.Get([]byte("dataset_version"))); got != index.manifest.DatasetVersion {
			return errors.New("category index dataset version mismatch")
		}
		if got := string(meta.Get([]byte("upstream_revision"))); got != index.manifest.UpstreamRevision {
			return errors.New("category index upstream revision mismatch")
		}
		declaredSuffixCount, err := strconv.Atoi(string(meta.Get([]byte("suffix_count"))))
		if err != nil || declaredSuffixCount < 0 {
			return errors.New("category index suffix count metadata is invalid")
		}
		for _, entry := range index.manifest.Categories {
			value := string(meta.Get([]byte(categoryKeyPrefix + entry.ID)))
			count, err := strconv.Atoi(value)
			if err != nil || count != entry.DomainCount {
				return fmt.Errorf("category index count metadata mismatch for %s", entry.ID)
			}
		}
		return nil
	})
}

func (index *Index) validate(rawManifest []byte) error {
	return index.db.View(func(tx *bolt.Tx) error {
		meta := tx.Bucket([]byte(metaBucketName))
		suffixesBucket := tx.Bucket([]byte(suffixBucketName))
		if meta == nil || suffixesBucket == nil {
			return errors.New("category index is missing required buckets")
		}
		if got := string(meta.Get([]byte("schema_version"))); got != strconv.Itoa(IndexSchemaVersion) {
			return fmt.Errorf("category index schema mismatch: %q", got)
		}
		if got := string(meta.Get([]byte("manifest_sha256"))); got != ManifestSHA256(rawManifest) {
			return errors.New("category index manifest hash mismatch")
		}
		if got := string(meta.Get([]byte("dataset_version"))); got != index.manifest.DatasetVersion {
			return errors.New("category index dataset version mismatch")
		}
		if got := string(meta.Get([]byte("upstream_revision"))); got != index.manifest.UpstreamRevision {
			return errors.New("category index upstream revision mismatch")
		}
		declaredSuffixCount, err := strconv.Atoi(string(meta.Get([]byte("suffix_count"))))
		if err != nil || declaredSuffixCount < 0 {
			return errors.New("category index suffix count metadata is invalid")
		}

		categoryCounts := make(map[string]int, len(index.manifest.Categories))
		for _, entry := range index.manifest.Categories {
			value := string(meta.Get([]byte(categoryKeyPrefix + entry.ID)))
			count, err := strconv.Atoi(value)
			if err != nil || count != entry.DomainCount {
				return fmt.Errorf("category index count metadata mismatch for %s", entry.ID)
			}
			categoryCounts[entry.ID] = 0
		}

		actualSuffixCount := 0
		err = suffixesBucket.ForEach(func(key, value []byte) error {
			if key == nil || value == nil {
				return errors.New("category index contains an invalid entry")
			}
			domain, err := NormalizeDomain(string(key))
			if err != nil || domain != string(key) {
				return fmt.Errorf("category index contains invalid suffix %q", string(key))
			}
			ids, err := decodeCategoryIDs(value)
			if err != nil {
				return err
			}
			actualSuffixCount++
			for _, id := range ids {
				categoryCounts[id]++
			}
			return nil
		})
		if err != nil {
			return err
		}
		if actualSuffixCount != declaredSuffixCount {
			return fmt.Errorf("category index suffix count mismatch: got %d want %d", actualSuffixCount, declaredSuffixCount)
		}
		for _, entry := range index.manifest.Categories {
			if categoryCounts[entry.ID] != entry.DomainCount {
				return fmt.Errorf("category index suffix data count mismatch for %s: got %d want %d", entry.ID, categoryCounts[entry.ID], entry.DomainCount)
			}
		}
		return nil
	})
}

func decodeCategoryIDs(value []byte) ([]string, error) {
	if len(value) == 0 {
		return nil, errors.New("category index contains an empty category value")
	}
	parts := bytes.Split(value, []byte("\x00"))
	ids := make([]string, 0, len(parts))
	for _, part := range parts {
		id := string(part)
		if !KnownCategory(id) {
			return nil, fmt.Errorf("category index contains unknown category %q", id)
		}
		ids = append(ids, id)
	}
	if !sort.StringsAreSorted(ids) {
		return nil, errors.New("category index category IDs are not deterministic")
	}
	for index := 1; index < len(ids); index++ {
		if ids[index] == ids[index-1] {
			return nil, errors.New("category index contains duplicate category IDs")
		}
	}
	return ids, nil
}

// Match returns every category whose listed suffix is the query name or one of
// its parents. It never walks from a listed subdomain up to a query parent.
func (index *Index) Match(qname string) ([]string, error) {
	if index == nil || index.db == nil {
		return nil, errors.New("category index is unavailable")
	}
	domain, err := NormalizeQName(qname)
	if err != nil {
		return nil, err
	}
	matched := make(map[string]struct{})
	err = index.db.View(func(tx *bolt.Tx) error {
		bucket := tx.Bucket([]byte(suffixBucketName))
		if bucket == nil {
			return errors.New("category index suffix bucket is unavailable")
		}
		for _, suffix := range suffixes(domain) {
			value := bucket.Get([]byte(suffix))
			if value == nil {
				continue
			}
			ids, err := decodeCategoryIDs(value)
			if err != nil {
				return err
			}
			for _, id := range ids {
				matched[id] = struct{}{}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result := make([]string, 0, len(matched))
	for id := range matched {
		result = append(result, id)
	}
	return sortCategoryIDs(result), nil
}
