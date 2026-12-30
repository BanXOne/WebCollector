package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Doupq/WebCollector/internal/browser"
)

const nihonTestSnapshotMaxBytes = 32 << 20

// DOMSnapshotInfo is the frontend-facing result of saving the current login
// browser DOM to the selected collection directory.
type DOMSnapshotInfo struct {
	URL        string `json:"url"`
	Title      string `json:"title"`
	HTMLPath   string `json:"htmlPath"`
	CapturedAt string `json:"capturedAt"`
}

// SaveCurrentDOMSnapshot captures the current page in the interactive login
// browser and writes it to outputDir/raw/page_NNNN.html. It never navigates or
// interacts with page controls. outputDir must be the dedicated output folder
// for the current collection.
func (s *CollectionService) SaveCurrentDOMSnapshot(outputDir string, sequence int) (*DOMSnapshotInfo, error) {
	if s == nil || s.browser == nil {
		return nil, errors.New("login browser is not available")
	}
	outputDir = strings.TrimSpace(outputDir)
	if outputDir == "" {
		return nil, errors.New("snapshot output directory is empty")
	}
	if sequence < 1 {
		return nil, errors.New("snapshot sequence must be at least one")
	}
	absoluteDir, err := filepath.Abs(filepath.Clean(outputDir))
	if err != nil {
		return nil, fmt.Errorf("resolve snapshot output directory: %w", err)
	}
	snapshot, err := s.browser.SnapshotLoginPage(context.Background(), nihonTestSnapshotMaxBytes)
	if err != nil {
		return nil, err
	}
	path, err := browser.SaveDOMSnapshot(absoluteDir, sequence, snapshot)
	if err != nil {
		return nil, err
	}
	return &DOMSnapshotInfo{
		URL: snapshot.URL, Title: snapshot.Title,
		HTMLPath: path, CapturedAt: snapshot.CapturedAt.Format("2006-01-02T15:04:05.000Z07:00"),
	}, nil
}
