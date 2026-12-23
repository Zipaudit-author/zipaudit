package main
import (
    "archive/zip"
    "bufio"
    "context"
    "crypto/sha256"
    "flag"
    "fmt"
    "io"
    "os"
    "os/signal"
    "path/filepath"
    "sort"
    "strings"
    "syscall"
    "time"
)
import "runtime" // required only on native Windows to pin the OS thread for COM inside folder picker (same pattern family as enableAnsiColors via syscall); pure Go standard library import - no external packages
import "unsafe"   // for unsafe pointer/struct passing through SyscallN, same style already used by this tool's native Windows code
const version = "7.0.1"
// ANSI console colors rely on ENABLE_VIRTUAL_TERMINAL_PROCESSING (same bit used by Windows Terminal / ConHost). The stdlib exports GetConsoleMode but not SetConsoleMode, so we load it from kernel32 with LoadLibrary/GetProcAddress and call it through SyscallN - all pure Go standard library calls (syscall package only) on native Windows; other platforms simply never reach this code path at runtime unless the OS is windows.
const vtAnsiProcessing = 0x0004 // ENABLE_VIRTUAL_TERMINAL_PROCESSING mode bit for a console handle
var useColor bool
func wrap(colorCode string, text string) string {
    if !useColor || colorCode == "" {
        return text
    }
    return "\x1b[" + colorCode + "m" + text + "\x1b[0m"
}
func green(text string) string  { return wrap("32", text) }
func yellow(text string) string { return wrap("33", text) }
func red(text string) string    { return wrap("31", text) }
// enableAnsiColors reports whether stdout is an interactive console capable of rendering ANSI codes. When it succeeds, the ENABLE_VIRTUAL_TERMINAL_PROCESSING bit is turned on for os.Stdout's console handle and useColor becomes true; otherwise output stays plain uncolored text. Any failure along the way silently falls back to plain mode (this tool never deletes files regardless).
func enableAnsiColors() bool {
    // Native Windows target only (this workspace produces the tool for this host's platform); GetConsoleMode/SetConsoleMode use kernel32 through LoadLibrary + SyscallN so no external packages are needed.
    info, err := os.Stdout.Stat()
    if err != nil || (info.Mode() & os.ModeCharDevice) == 0 {
        return false // stdout is redirected or not a console - keep output plain
    }
    handle, err := syscall.GetStdHandle(syscall.STD_OUTPUT_HANDLE)
    if err != nil || handle == 0 {
        return false
    }
    var mode uint32
    if err := syscall.GetConsoleMode(handle, &mode); err != nil {
        return false // not a console (or redirected under CI/pipes) - plain output is safer
    }
    newMode := mode | vtAnsiProcessing
    libHandle, err2 := syscall.LoadLibrary("kernel32.dll")
    if err2 != nil {
        return false
    }
    procAddr, err3 := syscall.GetProcAddress(libHandle, "SetConsoleMode")
    if err3 != nil || procAddr == 0 {
        return false
    }
    _, _, callErr := syscall.SyscallN(procAddr, uintptr(handle), uintptr(newMode))
    if callErr != 0 { // SetConsoleMode failed - keep plain output
        return false
    }
    useColor = true
    return true
}
type browseInfoW struct {
    hwndOwner      uintptr
    pidlRoot       uintptr
    pszDisplayName *uint16
    lpszTitle      *uint16
    ulFlags        uint32
    lpfn           uintptr
    lParam         uintptr
    iImage         int32
}

func pickFolderDialog() (string, bool) {
    runtime.LockOSThread()
    defer runtime.UnlockOSThread()

    ole32, err := syscall.LoadLibrary("ole32.dll")
    if err == nil && ole32 != 0 {
        if coInit, err := syscall.GetProcAddress(ole32, "CoInitializeEx"); err == nil && coInit != 0 {
            syscall.SyscallN(coInit, 0, 0x2) // COINIT_APARTMENTTHREADED
            if coUninit, err := syscall.GetProcAddress(ole32, "CoUninitialize"); err == nil && coUninit != 0 {
                defer syscall.SyscallN(coUninit)
            }
        }
    }

    shell32, err := syscall.LoadLibrary("shell32.dll")
    if err != nil || shell32 == 0 {
        return "", false
    }
    browseProc, err := syscall.GetProcAddress(shell32, "SHBrowseForFolderW")
    if err != nil || browseProc == 0 {
        return "", false
    }
    pathProc, err := syscall.GetProcAddress(shell32, "SHGetPathFromIDListW")
    if err != nil || pathProc == 0 {
        return "", false
    }

    title, _ := syscall.UTF16PtrFromString("Select folder for zipaudit to scan")
    displayBuf := make([]uint16, 260)
    bi := browseInfoW{
        pszDisplayName: &displayBuf[0],
        lpszTitle:      title,
        ulFlags:        0x0041, // BIF_RETURNONLYFSDIRS | BIF_NEWDIALOGSTYLE
    }

    pidl, _, _ := syscall.SyscallN(browseProc, uintptr(unsafe.Pointer(&bi)))
    if pidl == 0 {
        return "", false
    }
    if ole32 != 0 {
        if coFree, err := syscall.GetProcAddress(ole32, "CoTaskMemFree"); err == nil && coFree != 0 {
            defer syscall.SyscallN(coFree, pidl)
        }
    }

    pathBuf := make([]uint16, 32768)
    ok, _, _ := syscall.SyscallN(pathProc, pidl, uintptr(unsafe.Pointer(&pathBuf[0])))
    if ok == 0 {
        return "", false
    }
    return syscall.UTF16ToString(pathBuf), true
}
// Live progress counter & frozen elapsed scan timer (v6.2.0)
var itemsProcessed int
var lastProgress time.Time
var scanStart time.Time
var scanElapsed time.Duration
var progressActive bool
const statusWidth = 78
func isInteractiveConsole() bool {
    info, err := os.Stdout.Stat()
    return err == nil && (info.Mode() & os.ModeCharDevice) != 0
}
// truncatedName returns name shortened so that the whole status line fits within statusWidth characters; ASCII-safe ellipsis is used when truncating.
func truncatedName(prefixLen int, name string) string {
    r := []rune(name)
    maxLen := statusWidth - prefixLen
    if maxLen < 1 {
        return ""
    }
    if len(r) <= maxLen {
        return string(r)
    }
    if maxLen <= 3 {
        return string(r[:maxLen])
    }
    return string(r[:maxLen-3]) + "..."
}
func statusLine() string {
    prefix := fmt.Sprintf("Scanning: %d items | %ds | ", itemsProcessed, int(time.Since(scanStart).Seconds()))
    line := prefix + truncatedName(len(prefix), lastItemLabel)
    if len([]rune(line)) < statusWidth {
        line += strings.Repeat(" ", statusWidth-len([]rune(line)))
    } else if len([]rune(line)) > statusWidth {
        cut := []rune(line)[:statusWidth]
        line = string(cut)
    }
    return "\r" + line
}
var lastItemLabel string
// reportProgress increments the item count for one processed file/archive and, when interactive (and not -no-progress), writes a single-line in-place status update at most once every 100ms.
func reportProgress(label string) {
    lastItemLabel = label
    itemsProcessed++
    if !progressActive {
        return
    }
    now := time.Now()
    if now.Sub(lastProgress) < 100*time.Millisecond && itemsProcessed > 1 {
        return
    }
    lastProgress = now
    fmt.Print(statusLine())
}
func clearStatusLine() {
    if !progressActive {
        return
    }
    fmt.Print("\r" + strings.Repeat(" ", statusWidth) + "\r")
}
// maxMinorDifferenceBytes is the total byte budget for a change to count as a minor difference (<= 51200 bytes).
const maxMinorDifferenceBytes = 51200
var disablePause bool
func pauseIfNeeded() {
    if disablePause {
        return
    }
    fmt.Println("Press Enter to exit...")
    bufio.NewReader(os.Stdin).ReadBytes('\n')
}
func fatal(err error) {
    if err != nil {
        fmt.Fprintln(os.Stderr, "zipaudit: error:", err)
    } else {
        fmt.Fprintln(os.Stderr, "zipaudit: unknown error")
    }
    pauseIfNeeded()
    os.Exit(1)
}
func main() {
    target := flag.String("target", ".", "directory to inspect (top-level zips and same-name folders inside it)")
    showVersion := flag.Bool("version", false, "print version and exit")
    noPauseFlag := flag.Bool("no-pause", false, "do not wait for Enter before exiting (useful in scripts)")
    noColorFlag := flag.Bool("no-color", false, "disable ANSI color codes and emit plain uncolored text")
    quarantineFlag := flag.Bool("quarantine", false, "automatically move 100% identical extracted folders into a Dupes found <timestamp> subfolder without prompting")
    noProgressFlag := flag.Bool("no-progress", false, "disable live progress counter and frozen elapsed scan timer display")
    flag.Parse()
    targetExplicit := false
    flag.Visit(func(f *flag.Flag) {
        if f.Name == "target" {
            targetExplicit = true
        }
    })
    var root string
    if flag.NArg() > 0 {
        // Direct Windows Drag-and-Drop Support: dragging any folder onto the exe passes the dropped path as a positional argument after flag parsing, so set it directly here.
        root = flag.Arg(0)
    } else if !targetExplicit && !*showVersion {
        picked, ok := pickFolderDialog()
        if !ok {
            fmt.Println("Folder selection cancelled.")
            return
        }
        root = picked
    } else {
        root = *target
    }
    disablePause = *noPauseFlag
    useColor = !*noColorFlag && enableAnsiColors()
    progressActive = isInteractiveConsole() && !*noProgressFlag
    if *showVersion {
        fmt.Printf("zipaudit v%s\n", version)
        return
    }
    absRoot, err := filepath.Abs(root)
    if err != nil {
        fatal(err)
    }
    info, err := os.Stat(absRoot)
    if err != nil || !info.IsDir() {
        fatal(fmt.Errorf("target %s is not a directory: %v", absRoot, err))
    }
    // v7.0.1 graceful early scan abort on Ctrl+C (os.Interrupt)
    ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
    defer stop()
    identicalSoFar := 0
    itemsProcessed = 0
    // printEarlyAbort outputs the exact v7.0.1 cancellation summary line and preserves any existing pause-before-exit behavior so no files are moved or deleted on interrupt; main then returns normally (status code 0)
    abortExit := func() {
        clearStatusLine()
        fmt.Printf("Scan cancelled early: %d items checked, %d identical folder(s) found so far; no files moved\n", itemsProcessed, identicalSoFar)
        pauseIfNeeded()
    }
    scanStart = time.Now()
    entries, err := os.ReadDir(absRoot)
    if err != nil {
        fatal(err)
    }
    zips := []string{}
    foldersByName := map[string]string{} // lowercase folder name -> abs path
    for _, e := range entries {
        p := filepath.Join(absRoot, e.Name())
        if e.IsDir() && strings.HasPrefix(strings.ToLower(e.Name()), "dupes found ") {
            continue // ignore previous quarantine folders (v6.0.0)
        }
        if strings.HasSuffix(strings.ToLower(e.Name()), ".zip") && !e.IsDir() {
            zips = append(zips, p)
        } else if e.IsDir() {
            foldersByName[strings.ToLower(e.Name())] = p
        }
    }
    sort.Strings(zips)
    fmt.Printf("zipaudit %s scanning: %s\n\n=== Duplicate zip files (by SHA-256) ===\n", version, absRoot)
    if len(zips) == 0 {
        clearStatusLine()
        fmt.Print("no .zip files found at top level of target.\n\n")
    } else {
        hashes := map[string][]string{} // hash -> zip paths
        for _, z := range zips {
            if ctx != nil && ctx.Err() != nil { // v7.0.1 graceful early abort on Ctrl+C
                abortExit()
                return
            }
            h, err := fileHash(z)
            reportProgress(filepath.Base(z)) // count each archived/hashed item (v6.2.0 live progress counter)
            if err != nil {
                clearStatusLine()
                fmt.Print(red(fmt.Sprintf("  ERROR hashing %s: %v\n", z, err)))
                continue
            }
            hashes[h] = append(hashes[h], z)
        }
        anyDupes := false
        for h, ps := range hashes {
            if len(ps) > 1 {
                anyDupes = true
                clearStatusLine()
                fmt.Printf("DUPLICATE: %s\n", h)
                for _, p := range ps {
                    rel, _ := filepath.Rel(absRoot, p)
                    clearStatusLine()
                    fmt.Printf("  - %s\n", rel)
                }
            }
        }
        if !anyDupes {
            clearStatusLine()
            fmt.Println("No duplicate zip files (all hashes unique).")
        } else {
            // Report which to keep: first path alphabetically = suggested keeper.
            for _, ps := range hashes {
                if len(ps) > 1 {
                    sort.Strings(ps)
                    clearStatusLine()
                    fmt.Printf("  Suggested keeper per group: %s\n", relOf(absRoot, ps[0]))
                }
            }
        }
    }
    fmt.Println("\n=== Zip vs same-name folder (one file set comparison per zip/folder pair) ===")
    anyPairs := false
    quarantineCandidates := []string{} // abs paths of exact-match folders (v6.0.0)
    for _, z := range zips {
        if ctx != nil && ctx.Err() != nil { // v7.0.1 graceful early abort on Ctrl+C
            abortExit()
            return
        }
        base := strings.TrimSuffix(filepath.Base(z), filepath.Ext(z))
        folderAbs := foldersByName[strings.ToLower(base)]
        if folderAbs == "" {
            continue
        }
        anyPairs = true
        relZip, _ := filepath.Rel(absRoot, z)
        relFolder, _ := filepath.Rel(absRoot, folderAbs)
        clearStatusLine()
        fmt.Printf("\n%s vs folder %s\n", relZip, relFolder)
        zipFiles, err := readZipContents(ctx, z)
        if ctx != nil && ctx.Err() != nil { // v7.0.1 graceful early abort on Ctrl+C (do NOT print ERROR and do not move files)
            abortExit()
            return
        }
        if err != nil {
            clearStatusLine()
            fmt.Print(red(fmt.Sprintf("  ERROR reading zip: %v\n", err)))
            continue
        }
        folderFiles := map[string]fileInfo{}
        collectFolder(ctx, folderAbs, base, folderFiles) // keyed by relative path inside folder; aborts promptly on Ctrl+C (v7.0.1)
        if ctx != nil && ctx.Err() != nil { // v7.0.1 graceful early abort on Ctrl+C (do NOT move files or print final report)
            abortExit()
            return
        }
        zipBaseName := strings.ToLower(strings.TrimSuffix(filepath.Base(z), filepath.Ext(z)))
        unwrappedZip := false
        if stripped, ok := stripSingleTopLevelFolder(zipFiles, zipBaseName); ok {
            zipFiles = stripped
            unwrappedZip = true
        }
        unwrappedFolder := false
        if stripped, ok := stripSingleTopLevelFolder(folderFiles, zipBaseName); ok {
            folderFiles = stripped
            unwrappedFolder = true
        }
        if unwrappedZip {
            clearStatusLine()
            fmt.Print(yellow(fmt.Sprintf("  NOTE: zip side nested wrapper '%s' detected and stripped independently; comparison uses inner files only\n", base)))
        }
        if unwrappedFolder {
            clearStatusLine()
            fmt.Print(yellow(fmt.Sprintf("  NOTE: folder side nested wrapper '%s' detected and stripped independently; comparison uses inner files only\n", base)))
        }
        analysis := analyzeDifferences(zipFiles, folderFiles)
        if len(analysis.reasons) == 0 {
            clearStatusLine()
            fmt.Print(green(fmt.Sprintf("  RESULT: contents identical (relative paths + sizes + hashes match; no extra files in folder)\n")))
            clearStatusLine()
            fmt.Print(green(fmt.Sprintf("  RECOMMENDATION: Delete folder (extracted version is identical to zip).\n")))
            identicalSoFar++
            quarantineCandidates = append(quarantineCandidates, folderAbs) // track exact-match candidates for optional relocation (v6.0.0)
        } else {
            for _, r := range analysis.reasons {
                clearStatusLine()
                fmt.Printf("  - %s\n", r)
            }
            missingBytes := int64(0)
            extraBytes := int64(0)
            allIniExtra := true
            for _, sz := range analysis.missing {
                missingBytes += sz
            }
            for k, sz := range analysis.extra {
                extraBytes += sz
                if !strings.HasSuffix(strings.ToLower(k), ".ini") {
                    allIniExtra = false
                }
            }
            isMinorMissingOnly := analysis.modifiedCount == 0 && len(analysis.missing) >= 1 && len(analysis.missing) <= 2 && len(analysis.extra) == 0 && missingBytes <= maxMinorDifferenceBytes
            isMinorIniExtraOnly := analysis.modifiedCount == 0 && len(analysis.missing) == 0 && len(analysis.extra) >= 1 && len(analysis.extra) <= 2 && extraBytes <= maxMinorDifferenceBytes && allIniExtra
            isMinorExtraOnly := analysis.modifiedCount == 0 && len(analysis.missing) == 0 && len(analysis.extra) >= 1 && len(analysis.extra) <= 2 && extraBytes <= maxMinorDifferenceBytes
            if isMinorMissingOnly {
                clearStatusLine()
                fmt.Print(yellow(fmt.Sprintf("  RESULT: minor difference (only small file(s) missing from folder)\n")))
                clearStatusLine()
                fmt.Print(yellow(fmt.Sprintf("  RECOMMENDATION: Safe to delete folder if missing file(s) are unneeded.\n")))
            } else if isMinorIniExtraOnly {
                clearStatusLine()
                fmt.Print(yellow(fmt.Sprintf("  RESULT: minor difference (only small .ini config file(s) added in folder)\n")))
                clearStatusLine()
                fmt.Print(yellow(fmt.Sprintf("  RECOMMENDATION: Safe to delete folder if generated .ini settings are unneeded (or back up .ini first).\n")))
            } else if isMinorExtraOnly {
                clearStatusLine()
                fmt.Print(yellow(fmt.Sprintf("  RESULT: minor difference (only small extra file(s) in folder)\n")))
                clearStatusLine()
                fmt.Print(yellow(fmt.Sprintf("  RECOMMENDATION: Safe to delete folder if extra file(s) are unneeded.\n")))
            } else {
                clearStatusLine()
                fmt.Print(red(fmt.Sprintf("  RESULT: contents differ (missing/added/modified or extra files in folder)\n")))
                clearStatusLine()
                fmt.Print(red(fmt.Sprintf("  RECOMMENDATION: Keep folder (extracted version has changes; review zip before deleting).\n")))
            }
        }
    }
    if !anyPairs {
        fmt.Println("No zip/folder name pairs found (expected e.g. X.zip next to folder X).")
    }
    // Live progress machinery (v6.2.0): clear the in-place status line and freeze+print elapsed scan time before final output
    clearStatusLine()
    scanElapsed = time.Since(scanStart)
    fmt.Printf("Scan completed in %v.\n\n", scanElapsed.Round(10*time.Millisecond)) // v7.0.1 rounded elapsed timer display
    // v6.0.0 optional safe quarantine relocation of exact-match extracted folders
    if len(quarantineCandidates) > 0 {
        ts := time.Now().Format("20060102-150405")
        proceed := *quarantineFlag // -quarantine skips prompt entirely (v6.0.0)
        if !proceed && !disablePause {
            clearStatusLine() // v6.2.0: no live status line may linger on the prompt frame (and any reprint overlaps cleanly)
            scanElapsed = time.Since(scanStart) // freeze Elapsed before waiting for user input (v6.2.0) so the timer does not inflate during [y/N] wait, even if earlier summary print used an unfrozen snapshot
            fmt.Printf("Move %d identical folder(s) to \"Dupes found %s\"? [y/N]: ", len(quarantineCandidates), ts)
            line, _ := bufio.NewReader(os.Stdin).ReadBytes('\n')
            answer := strings.ToLower(strings.TrimSpace(string(line)))
            proceed = answer == "y" || answer == "yes"
        }
        if !proceed {
            fmt.Print(yellow(fmt.Sprintf("Quarantine relocation skipped (dry-run only; nothing moved)\n")))
        } else {
            qdir := filepath.Join(absRoot, "Dupes found "+ts)
            if err := os.MkdirAll(qdir, 0755); err != nil {
                fmt.Print(yellow(fmt.Sprintf("SKIPPED (locked or error): Dupes found %s could not be created: %v\n", ts, err)))
            } else {
                for _, folderAbs := range quarantineCandidates {
                    baseName := filepath.Base(folderAbs)
                    dest := filepath.Join(qdir, baseName)
                    if err := os.Rename(folderAbs, dest); err != nil {
                        fmt.Print(yellow(fmt.Sprintf("SKIPPED (locked or error): %s: %v\n", baseName, err)))
                        continue
                    }
                    fmt.Print(green(fmt.Sprintf("MOVED: %s -> Dupes found %s\\%s\n", baseName, ts, baseName)))
                }
            }
        }
    }
    fmt.Println("\nNothing deleted or moved by this report except optional v6.1.0 quarantine relocation (strict dry-run unless -quarantine is set or interactive [y/N] approval is given) -- zero deletions, v7.0.1.")
    pauseIfNeeded()
}
type fileInfo struct {
    size int64
    hash string
}
func relOf(absRoot, path string) string {
    rel, err := filepath.Rel(absRoot, path)
    if err != nil {
        return path
    }
    return rel
}
func collectFolder(ctx context.Context, folderAbs string, _ string, out map[string]fileInfo) {
    if ctx != nil && ctx.Err() != nil {
        return // graceful early abort (v7.0.1): stop scanning promptly when interrupted
    }
    filepath.Walk(folderAbs, func(p string, info os.FileInfo, err error) error {
        if ctx != nil && ctx.Err() != nil {
            return context.Canceled // abort walk promptly on Ctrl+C (v7.0.1 early scan abort)
        }
        if err != nil {
            return nil // skip unreadable paths; reported implicitly as absent is acceptable for a report tool
        }
        rel, _ := filepath.Rel(folderAbs, p)
        key := strings.ToLower(filepath.ToSlash(rel))
        if info.IsDir() {
            return nil
        }
        reportProgress(rel) // count each folder file processed in the comparison hashing pass (v6.2.0)
        h, err := sha256File(p)
        if err != nil {
            out[key] = fileInfo{size: info.Size(), hash: "ERROR"}
            return nil
        }
        out[key] = fileInfo{size: info.Size(), hash: h}
        return nil
    })
}
func stripSingleTopLevelFolder(files map[string]fileInfo, wrapper string) (map[string]fileInfo, bool) {
    // If every key lives under a single top-level folder whose name matches the zip/folder base name,
    // treat that redundant wrapper as removable and return paths relative to its inner content.
    if len(files) == 0 || strings.TrimSpace(wrapper) == "" {
        return files, false
    }
    prefix := strings.ToLower(wrapper) + "/"
    for k := range files {
        lk := strings.ToLower(strings.TrimRight(k, "/"))
        if !strings.HasPrefix(lk, prefix) {
            return files, false
        }
    }
    out := make(map[string]fileInfo, len(files))
    for k, v := range files {
        lk := strings.ToLower(strings.TrimRight(k, "/"))
        rest := strings.TrimSpace(lk[len(prefix):])
        if len(rest) == 0 {
            return files, false
        }
        out[rest] = v
    }
    if len(out) != len(files) {
        return files, false // collision after strip; do not silently collapse entries
    }
    return out, true
}
type diffAnalysis struct {
    reasons       []string
    missing       map[string]int64 // key -> zip size for files absent from folder
    extra         map[string]int64 // key -> folder size for files only in folder
    modifiedCount int               // files present on both sides whose size/hash differs
}
func analyzeDifferences(zipFiles map[string]fileInfo, folder map[string]fileInfo) diffAnalysis {
    out := diffAnalysis{missing: map[string]int64{}, extra: map[string]int64{}}
    var reasons []string
    for k, zi := range zipFiles {
        fi, ok := folder[k]
        if !ok {
            out.missing[k] = zi.size
            reasons = append(reasons, fmt.Sprintf("missing in folder: %s", k))
            continue
        }
        if zi.size != fi.size {
            out.modifiedCount++
            reasons = append(reasons, fmt.Sprintf("size differs: %s (zip=%d folder=%d)", k, zi.size, fi.size))
        } else if zi.hash != fi.hash && zi.hash != "ERROR" {
            out.modifiedCount++
            reasons = append(reasons, fmt.Sprintf("content differs: %s (sha256 mismatch)", k))
        }
    }
    for k := range folder {
        if _, ok := zipFiles[k]; !ok {
            out.extra[k] = folder[k].size
            reasons = append(reasons, fmt.Sprintf("extra in folder: %s", k))
        }
    }
    sort.Strings(reasons)
    out.reasons = reasons
    return out
}
func readZipContents(ctx context.Context, path string) (map[string]fileInfo, error) {
    if ctx != nil && ctx.Err() != nil {
        return nil, context.Canceled // graceful early abort (v7.0.1): no file/folder moves on interrupt
    }
    r, err := zip.OpenReader(path)
    if err != nil {
        return nil, err
    }
    defer r.Close()
    out := map[string]fileInfo{}
    for _, f := range r.File {
        if ctx != nil && ctx.Err() != nil {
            return nil, context.Canceled // graceful early abort (v7.0.1)
        }
        key := strings.ToLower(strings.TrimRight(filepath.ToSlash(f.Name), "/"))
        if len(key) == 0 || f.FileInfo().IsDir() {
            continue
        }
        reportProgress(f.Name) // count each zip file processed in the comparison hashing pass (v6.2.0)
        rc, err := f.Open()
        if err != nil {
            return nil, err
        }
        h := sha256.New()
        var size int64
        bufSize := 1 << 20
        tmp := make([]byte, bufSize)
        for {
            n, rerr := rc.Read(tmp)
            if n > 0 {
                h.Write(tmp[:n])
                size += int64(n)
            }
            if rerr == io.EOF {
                break
            }
            if rerr != nil {
                rc.Close()
                return nil, rerr
            }
        }
        rc.Close()
        out[key] = fileInfo{size: size, hash: fmt.Sprintf("%x", h.Sum(nil))}
    }
    return out, nil
}
func sha256File(path string) (string, error) {
    f, err := os.Open(path)
    if err != nil {
        return "", err
    }
    defer f.Close()
    h := sha256.New()
    _, err = io.Copy(h, f)
    if err != nil {
        return "", err
    }
    return fmt.Sprintf("%x", h.Sum(nil)), nil
}
func fileHash(path string) (string, error) { return sha256File(path) }