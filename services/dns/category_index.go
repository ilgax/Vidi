package main

import (
	"errors"
	"strings"
	"sync/atomic"

	"dns/categorydata"
)

var stableCategoryIDs = func() []string {
	catalog := categorydata.Catalog()
	ids := make([]string, 0, len(catalog))
	for _, category := range catalog {
		ids = append(ids, category.ID)
	}
	return ids
}()

type categoryIndex struct {
	index   *categorydata.Index
	healthy atomic.Bool
}

func openCategoryIndex(path string) (*categoryIndex, error) {
	return openCategoryIndexWithManifest(path, "data/manifest.json")
}

func openCategoryIndexWithManifest(path, manifestPath string) (*categoryIndex, error) {
	index, err := categorydata.OpenIndex(path, manifestPath)
	if err != nil {
		return nil, err
	}
	wrapped := &categoryIndex{index: index}
	wrapped.healthy.Store(true)
	return wrapped, nil
}

func (index *categoryIndex) close() error {
	if index == nil {
		return nil
	}
	index.healthy.Store(false)
	return index.index.Close()
}

func (index *categoryIndex) matches(domain string) ([]string, error) {
	if index == nil || index.index == nil || !index.healthy.Load() {
		return nil, errors.New("category index is unhealthy")
	}
	matches, err := index.index.Match(domain)
	if err != nil {
		index.healthy.Store(false)
		return nil, err
	}
	return matches, nil
}

func (index *categoryIndex) validate() error {
	if index == nil || index.index == nil || !index.healthy.Load() {
		return errors.New("category index is unhealthy")
	}
	// OpenIndex performs a full immutable-index validation before the DNS
	// listener is started. Runtime lookups mark the atomic health flag false
	// on any bbolt/index error. Docker health probes therefore only need this
	// in-memory readiness check; reopening a bbolt read transaction on every
	// probe can make health checks contend with live DNS traffic on constrained
	// production containers and trigger a false rollback.
	return nil
}

func normalizeDNSName(value string) (string, bool) {
	if strings.TrimSpace(value) == "." {
		return ".", true
	}
	normalized, err := categorydata.NormalizeQName(value)
	return normalized, err == nil && normalized != ""
}

func domainSuffixes(domain string) []string {
	suffixes := make([]string, 0)
	for current := domain; current != ""; {
		suffixes = append(suffixes, current)
		separator := -1
		for index, char := range current {
			if char == '.' {
				separator = index
				break
			}
		}
		if separator < 0 {
			break
		}
		current = current[separator+1:]
	}
	return suffixes
}
