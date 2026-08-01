package main

import (
	"fmt"
	"strings"
	"testing"

	"dns/categorydata"
)

func TestParserNormalizesAndRejectsIndividualInvalidCandidates(t *testing.T) {
	raw := strings.Join([]string{
		"# comment",
		"example.com",
		"EXAMPLE.com",
		"bücher.example.",
		"127.0.0.1",
		"bad_name.example",
		"*.wild.example",
		"singlelabel",
	}, "\n")
	domains, err := categorydata.ParseFeed(strings.NewReader(raw), "domains")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(domains) != "[example.com xn--bcher-kva.example]" {
		t.Fatalf("domains = %v", domains)
	}
}

func TestCatalogContainsExactlyTheFrozenEighteen(t *testing.T) {
	catalog := categorydata.Catalog()
	if len(catalog) != 18 {
		t.Fatalf("catalog size = %d", len(catalog))
	}
	want := []string{
		"abuse", "crypto", "fraud", "malware", "phishing", "ransomware", "redirect", "scam",
		"drugs", "gambling", "piracy", "porn", "torrent", "facebook", "tiktok", "twitter", "ads", "tracking",
	}
	for index, category := range catalog {
		if category.ID != want[index] {
			t.Fatalf("category %d = %q", index, category.ID)
		}
	}
}
