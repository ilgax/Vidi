package categorydata

import "sort"

// Category is the frozen public category catalog shared by the DNS dataset and
// Core's policy identifiers.
type Category struct {
	ID    string
	Group string
}

var frozenCatalog = []Category{
	{ID: "abuse", Group: "Security"},
	{ID: "crypto", Group: "Security"},
	{ID: "fraud", Group: "Security"},
	{ID: "malware", Group: "Security"},
	{ID: "phishing", Group: "Security"},
	{ID: "ransomware", Group: "Security"},
	{ID: "redirect", Group: "Security"},
	{ID: "scam", Group: "Security"},
	{ID: "drugs", Group: "Content"},
	{ID: "gambling", Group: "Content"},
	{ID: "piracy", Group: "Content"},
	{ID: "porn", Group: "Content"},
	{ID: "torrent", Group: "Content"},
	{ID: "facebook", Group: "Social"},
	{ID: "tiktok", Group: "Social"},
	{ID: "twitter", Group: "Social"},
	{ID: "ads", Group: "Privacy"},
	{ID: "tracking", Group: "Privacy"},
}

// Catalog returns a copy so callers cannot mutate the frozen ordering.
func Catalog() []Category {
	return append([]Category(nil), frozenCatalog...)
}

func KnownCategory(id string) bool {
	for _, category := range frozenCatalog {
		if category.ID == id {
			return true
		}
	}
	return false
}

func CategoryGroup(id string) (string, bool) {
	for _, category := range frozenCatalog {
		if category.ID == id {
			return category.Group, true
		}
	}
	return "", false
}

func sortCategoryIDs(ids []string) []string {
	result := append([]string(nil), ids...)
	sort.Strings(result)
	return result
}
