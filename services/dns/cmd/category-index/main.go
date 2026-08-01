package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"dns/categorydata"
)

func main() {
	manifestPath := flag.String("manifest", "data/manifest.json", "manifest path")
	outputPath := flag.String("output", "", "bbolt output path")
	sourceDir := flag.String("source-dir", "", "local upstream feed directory")
	fetch := flag.Bool("fetch", false, "download pinned feeds during this build")
	updateManifest := flag.Bool("update-manifest", false, "download and update only the manifest")
	revision := flag.String("revision", "", "immutable upstream commit revision")
	datasetVersion := flag.String("dataset-version", "", "dataset version to write")
	allowLargeChange := flag.Bool("allow-large-change", false, "explicitly allow normalized count changes over 20 percent")
	verify := flag.Bool("verify", false, "open and validate an existing read-only index")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	options := categorydata.FeedSourceOptions{
		SourceDir: *sourceDir,
		Fetch:     *fetch,
		Client:    &http.Client{Timeout: 5 * time.Minute},
	}

	if *updateManifest {
		changes, err := categorydata.UpdateManifest(ctx, *manifestPath, *revision, *datasetVersion, options, *allowLargeChange)
		if err != nil {
			writeResult(map[string]any{"changes": changes, "error": err.Error()})
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		writeResult(map[string]any{"changes": changes, "manifest": *manifestPath})
		return
	}
	if *verify {
		if *outputPath == "" {
			fail("--output is required with --verify")
		}
		index, err := categorydata.OpenIndex(*outputPath, *manifestPath)
		if err != nil {
			fail(err.Error())
		}
		defer func() { _ = index.Close() }()
		writeResult(map[string]any{"manifest": *manifestPath, "index": *outputPath, "valid": true})
		return
	}
	if *outputPath == "" {
		fail("--output is required unless --update-manifest or --verify is used")
	}
	report, err := categorydata.BuildIndex(ctx, *manifestPath, *outputPath, options)
	if err != nil {
		fail(err.Error())
	}
	writeResult(report)
}

func writeResult(value any) {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		fail(err.Error())
	}
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(1)
}
