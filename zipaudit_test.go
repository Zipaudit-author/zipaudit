package main

import (
    "archive/zip"
    "context"
    "os"
    "path/filepath"
    "strings"
    "testing"
    "time"
)

type fixtureFile struct { name string; data []byte }

func writeZip(t *testing.T, zipPath string, files []fixtureFile) {
    t.Helper()
    out, err := os.Create(zipPath)
    if err != nil { t.Fatalf("create zip: %v", err) }
    w := zip.NewWriter(out)
    for _, f := range files {
        fw, err := w.Create(f.name)
        if err != nil { t.Fatalf("create entry %s: %v", f.name, err) }
        if _, err := fw.Write(f.data); err != nil { t.Fatalf("write entry %s: %v", f.name, err) }
    }
    if err := w.Close(); err != nil { t.Fatalf("close zip writer: %v", err) }
    if err := out.Close(); err != nil { t.Fatalf("close zip file: %v", err) }
}

func buildBaselineFixtures(t *testing.T, tmp string) (zipPath, folderAbs string) {
    t.Helper()
    files := []fixtureFile{
        {name: "hello.txt", data: []byte("alpha beta gamma stable ASCII fixture content line one for zip comparison tests\n")},
        {name: "note.csv", data: []byte("id,label\n1,sample row with deterministic bytes only no extended Unicode symbols anywhere either\n2,second sample stable ASCII fixture record here deliberately as fixed baseline content for tests\n")},
    }
    zipPath = filepath.Join(tmp, "baseline.zip")
    folderAbs = filepath.Join(tmp, "folder")
    if err := os.MkdirAll(folderAbs, 0755); err != nil { t.Fatalf("mkdir: %v", err) }
    for _, f := range files {
        dest := filepath.Join(folderAbs, f.name)
        if err := os.WriteFile(dest, f.data, 0644); err != nil { t.Fatalf("write folder fixture %s: %v", f.name, err) }
    }
    writeZip(t, zipPath, files)
    return zipPath, folderAbs
}

func withQuietProgress(t *testing.T) {
    t.Helper()
    saved := progressActive
    progressActive = false
    t.Cleanup(func() { progressActive = saved })
}

func compareFixturePair(t *testing.T, zipPath, folderAbs string) diffAnalysis {
    t.Helper()
    withQuietProgress(t)
    zipFiles, err := readZipContents(context.Background(), zipPath)
    if err != nil { t.Fatalf("readZipContents: %v", err) }
    folderFiles := map[string]fileInfo{}
    collectFolder(context.Background(), folderAbs, "", folderFiles)
    return analyzeDifferences(zipFiles, folderFiles)
}

func reasonsContain(analysis diffAnalysis, needle string) bool {
    for _, r := range analysis.reasons { if strings.Contains(r, needle) { return true } }
    return false
}

func TestIdenticalZipAndFolderPairAreDetected(t *testing.T) {
    tmp := t.TempDir()
    zipPath, folderAbs := buildBaselineFixtures(t, tmp)
    analysis := compareFixturePair(t, zipPath, folderAbs)
    if len(analysis.reasons) != 0 || len(analysis.missing) != 0 || len(analysis.extra) != 0 {
        t.Fatalf("identical fixtures should produce no findings; reasons=%v missing=%v extra=%v", analysis.reasons, analysis.missing, analysis.extra)
    }
}

func TestModifiedExtractedFileIsFlaggedAsMismatch(t *testing.T) {
    tmp := t.TempDir()
    zipPath, folderAbs := buildBaselineFixtures(t, tmp)
    target := filepath.Join(folderAbs, "hello.txt")
    original, err := os.ReadFile(target)
    if err != nil { t.Fatalf("read extracted target: %v", err) }
    modified := make([]byte, len(original))
    for i := range modified { modified[i] = 0xFF }
    if err := os.WriteFile(target, modified, 0644); err != nil { t.Fatalf("write mutated target: %v", err) }
    analysis := compareFixturePair(t, zipPath, folderAbs)
    if !reasonsContain(analysis, "hello.txt") {
        t.Fatalf("expected reasons to mention hello.txt; got %v", analysis.reasons)
    }
    if len(analysis.missing) != 0 || len(analysis.extra) != 0 {
        t.Fatalf("unexpected missing/extra entries: missing=%v extra=%v", analysis.missing, analysis.extra)
    }
}

func TestMissingFolderFileIsFlaggedAsMismatch(t *testing.T) {
    tmp := t.TempDir()
    zipPath, folderAbs := buildBaselineFixtures(t, tmp)
    if err := os.Remove(filepath.Join(folderAbs, "hello.txt")); err != nil { t.Fatalf("remove extracted target: %v", err) }
    analysis := compareFixturePair(t, zipPath, folderAbs)
    if _, ok := analysis.missing["hello.txt"]; !ok {
        t.Fatalf("expected missing entry for hello.txt; got %v reasons=%v", analysis.missing, analysis.reasons)
    }
    if len(analysis.extra) != 0 { t.Fatalf("unexpected extras: %v", analysis.extra) }
}

func TestExtraFolderFileIsFlaggedAsMismatch(t *testing.T) {
    tmp := t.TempDir()
    zipPath, folderAbs := buildBaselineFixtures(t, tmp)
    target := filepath.Join(folderAbs, "extra_note.txt")
    if err := os.WriteFile(target, []byte("stable ASCII extras payload only no Unicode below\n"), 0644); err != nil { t.Fatalf("write extra folder file: %v", err) }
    analysis := compareFixturePair(t, zipPath, folderAbs)
    if _, ok := analysis.extra["extra_note.txt"]; !ok {
        t.Fatalf("expected extra entry for extra_note.txt; got %v reasons=%v", analysis.extra, analysis.reasons)
    }
    if len(analysis.missing) != 0 { t.Fatalf("unexpected missing entries: %v", analysis.missing) }
}

func TestEarlyCancellationStopsScanCleanly(t *testing.T) {
    tmp := t.TempDir()
    zipPath, folderAbs := buildBaselineFixtures(t, tmp)
    originalHashes := map[string]string{}
    for _, name := range []string{"hello.txt", "note.csv"} {
        h, err := sha256File(filepath.Join(folderAbs, name))
        if err != nil { t.Fatalf("hash fixture %s: %v", name, err) }
        originalHashes[name] = h
    }
    ctx, cancel := context.WithCancel(context.Background())
    cancel()
    if _, err := readZipContents(ctx, zipPath); err == nil { t.Fatal("readZipContents must return error with canceled context") }
    collectFolder(ctx, folderAbs, "", map[string]fileInfo{})
    for _, name := range []string{"hello.txt", "note.csv"} {
        hAfter, err := sha256File(filepath.Join(folderAbs, name))
        if err != nil { t.Fatalf("rehash fixture %s: %v", name, err) }
        if originalHashes[name] != hAfter { t.Fatalf("folder content changed during early cancellation for %s", name) }
    }
}

func TestRoundElapsedTimerFormattingSubMillisecond(t *testing.T) {
    rawDuration := 10*time.Minute + time.Second*54 + 520 * time.Millisecond
    rounded := rawDuration.Round(10 * time.Millisecond)
    if got := rounded.String(); got != "10m54.52s" { t.Fatalf("expected 10m54.52s, got %s", got) }
}
