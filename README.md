# zipaudit

A standalone, zero-dependency Windows CLI utility that identifies duplicate `.zip` archives and compares `.zip` files against same-named extracted folders, moving 100% identical folders into a timestamped quarantine folder so you can review or delete them on your own terms.

> [!IMPORTANT]
> **Strictly non-destructive by design.** `zipaudit` contains **zero deletion logic**. It acts strictly as an identifier and organizer: 100% identical extracted folders are only moved into a timestamped `Dupes found YYYYMMDD-HHMMSS` subfolder after explicit confirmation (or `-quarantine`). Once quarantined, you decide whether to keep them or delete the folder yourself. Higher-risk automation (Recycle Bin removal, permanent deletion, or third-party drive-wiping integrations) is intentionally kept out of `zipaudit` and would live in a separate dedicated tool if demand is ever there.

> [!NOTE]
> **Built almost entirely with AI (with human direction and testing).** Roughly 95%+ of the code and documentation was written iteratively by a local LLM (`Inkling-2-Mini` via `Strata`) with architectural review and code audits via `Google AI`, directed and tested on Windows 10 by a human. If you do not trust or want AI-written utilities, you can audit `main.go` directly (single file, Go standard library only) or simply move on to another project.

> [!TIP]
> **Integrating `zipaudit` into your own project or toolset?** Completely optional and non-binding under the MIT License, of course, but if you find this tool useful enough to build into your own scripts, workflow, or project, please drop a quick note in Discussions or Issues to let me know. I'd genuinely appreciate hearing that this human-directed, albeit mostly AI-built utility came in handy!

Current version: `7.0.1`

---

## Common Use Cases

- **Mod & Asset Archive Clutter:** Clean up `Downloads` or staging folders full of downloaded game mods, 3D assets, or audio packs where both `ModName.zip` and the extracted `ModName\` folder sit side by sideâ€”while automatically sparing folders where you edited a `.ini` or config file.
- **Repeat Downloads & Renamed Copies:** Catch identical `.zip` files downloaded multiple times under different filenames (for example, `pack.zip` vs `pack (1).zip`) via SHA-256 hash comparison.
- **Safe Pre-Delete Triage:** Quarantine 100% unmodified extracted folders into a single timestamped `Dupes found` folder so you can verify everything works before permanently deleting anything yourself.

---

## Scope & Boundaries

To keep `zipaudit` fast, predictable, and safe to run against large archive collections, it enforces clear boundaries:

- **Non-destructive quarantine only:** `zipaudit` will not add auto-delete, Recycle Bin removal, or drive-scrubbing features. Any higher-risk destructive workflows belong in a separate sister project rather than inside `zipaudit`.
- **Standard `.zip` archives only:** Does not inspect `.7z`, `.rar`, or `.tar` archives.
- **Single-level folder scan:** Scans the target directory only; does not recursively crawl nested subdirectories.
- **Strict quarantine threshold:** Only folders with **zero** differences (`0` missing, `0` extra, `0` modified files) are eligible to be moved. Any folder with even a minor `.ini` or `.txt` change is left untouched and flagged for manual review.
- **Zero external dependencies:** Built 100% with the Go standard library (`archive/zip`, `crypto/sha256`, `syscall`, etc.).

---

## Quick Start

### Option 1: Run the Prebuilt Windows Binary
1. Download `zipaudit-v7.0.exe` from the **Releases** page.
2. Choose whichever launch method fits best:
   - **Double-click `zipaudit-v7.0.exe`:** Opens a native Windows folder picker dialog so you can choose a directory without opening a terminal (cancelling exits cleanly).
   - **Drag and drop:** Drag any folder directly onto `zipaudit-v7.0.exe` in Windows Explorer to scan it immediately.
   - **Command line (PowerShell / Command Prompt):**
     ```powershell
     .\zipaudit-v7.0.exe "D:\Path\To\Archives"
     ```
3. Review the color-coded summary and answer `[y/N]` if 100% identical extracted folders are eligible for quarantine. *(Need to stop a large scan early? Press `Ctrl+C` to cancel cleanly with a partial summary and zero files moved—single-key `Esc` cancellation is planned for a future update.)*

*(Note on Windows SmartScreen: Because this is an unsigned hobby binary compiled locally with Go, Windows Defender SmartScreen may show an "Unknown publisher" prompt on first run. If you prefer not to bypass SmartScreen, inspect `main.go` and compile it yourself in 2 seconds using Option 2.)*

### Option 2: Build from Source
Requires Go 1.21+ on Windows:
```powershell
go test ./...
go build -o zipaudit-v7.0.exe .
```

---

## CLI Flags

| Flag | Description |
| :--- | :--- |
| `-target <path>` | Target directory to scan (skips the folder picker dialog; optional if passed as a positional drag-and-drop argument). |
| `-quarantine` | Automatically move 100% identical extracted folders into `Dupes found YYYYMMDD-HHMMSS` without prompting. |
| `-no-color` | Disable ANSI console color output. |
| `-no-progress` | Disable the live progress counter and frozen elapsed scan timer display. |
| `-no-pause` | Skip the `Press Enter to exit...` prompt when launched outside an interactive terminal. |
| `-version` | Print the current version and exit immediately. |

---

## How Comparison Works

1. **Duplicate `.zip` Detection:** Hashes every `.zip` file in the target folder with SHA-256 and groups byte-identical archives.
2. **Zip-vs-Folder Audit:** Pairs each `<name>.zip` with a same-named `<name>` folder and compares every file by relative path, byte size, and SHA-256 hash.
3. **Wrapper-Folder Stripping:** Automatically unwraps a single nested top-level folder on either side (for example, `ModName.zip` containing `ModName\...` compared against `ModName\...`) so packaging quirks do not cause false mismatches.
4. **Smart Difference Classification:**
   - **Exact Match:** `0` differing files -> eligible for safe quarantine.
   - **Minor Difference:** `0` modified files, `<= 2` differing files, and `<= 50 KB` total delta -> separates minor missing files, minor added `.ini` config files, and minor added other files from major changes.
   - **Significant Difference:** Modified files or larger file deltas -> clearly flagged as keep/review.
5. **Quarantine Folder Exclusion:** Any directory starting with `Dupes found ` (case-insensitive) is automatically ignored on future scans.

---

## Development & Credits

- **Local LLM:** `Inkling-2-Mini` (`ISTA-DASLab/Inkling-2-Mini-GSQ-RCO-GGUF`, `IQ3_S`) [Apache 2.0]
- **Agent Harness:** `Strata` (`@earendil-works/pi-ai`) [MIT]
- **Architecture & Code Audits:** `Google AI`
- **Language & Runtime:** Go Standard Library [BSD-3-Clause]

Bug reports and edge-case findings are welcome. Please keep **Scope & Boundaries** above in mind before opening feature requests.

---

## License

Source code is licensed under the **MIT License** -- see the [`LICENSE`](LICENSE) file for details.
