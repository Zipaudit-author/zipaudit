# zipaudit

A standalone, zero-dependency Windows CLI utility that audits a folder for duplicate `.zip` archives and compares `.zip` files against same-named extracted folders before safely quarantining 100% identical folders.

**Safety Guarantee:** `zipaudit` contains **zero deletion logic**. It never deletes files or folders. Identical extracted folders are only moved into a timestamped `Dupes found YYYYMMDD-HHMMSS` subfolder after explicit confirmation (or `-quarantine`).

Current version: `6.1.0`

---

## Scope & Guardrails

To keep this tool fast, predictable, and easy to audit, it intentionally enforces strict boundaries:

- **Standard `.zip` archives only:** Does not inspect `.7z`, `.rar`, or `.tar` archives.
- **Single-level folder scan:** Scans the target directory only; does not recursively crawl nested subdirectories.
- **Non-destructive quarantine only:** Only folders with **zero** differences (`0` missing, `0` extra, `0` modified files) are eligible to be moved. Any folder with even a minor `.ini` or `.txt` change is left untouched and flagged for manual review.
- **No external dependencies:** Built 100% with the Go standard library (`archive/zip`, `crypto/sha256`, `syscall`, etc.).

---

## Quick Start

### Option 1: Run the Prebuilt Windows Binary
1. Download `zipaudit-v6.1.exe` from the **Releases** page.
2. **Drag and drop** any folder directly onto `zipaudit-v6.1.exe` in Windows Explorer, **or** run it from PowerShell / Command Prompt:
   ```powershell
   .\zipaudit-v6.1.exe "D:\Path\To\Archives"
   ```
3. Review the color-coded summary and answer `[y/N]` if 100% identical extracted folders are eligible for quarantine.

*(Note on Windows SmartScreen: Because this is an unsigned hobby binary compiled locally with Go, Windows Defender SmartScreen may show an "Unknown publisher" prompt on first run. If you prefer not to bypass SmartScreen, inspect `main.go` and compile it yourself in 2 seconds using Option 2.)*

### Option 2: Build from Source
Requires Go 1.21+ on Windows:
```powershell
go build -o zipaudit-v6.1.exe .
```

---

## CLI Flags

| Flag | Description |
| :--- | :--- |
| `-target <path>` | Target directory to scan (optional if passed as a positional drag-and-drop argument; defaults to `.`). |
| `-quarantine` | Automatically move 100% identical extracted folders into `Dupes found YYYYMMDD-HHMMSS` without prompting. |
| `-no-color` | Disable ANSI console color output. |
| `-no-pause` | Skip the `Press Enter to exit...` prompt when launched outside an interactive terminal. |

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

This project was developed iteratively (~95%+ AI-assisted) as a practical local-AI coding experiment--built and tested on Windows 10 using local inference rather than hand-written boilerplate:

- **Local LLM:** `Inkling-2-Mini` (`ISTA-DASLab/Inkling-2-Mini-GSQ-RCO-GGUF`, `IQ3_S`) [Apache 2.0]
- **Agent Harness:** `Strata` (`@earendil-works/pi-ai`) [MIT]
- **Architecture & Code Audits:** `Google AI`
- **Language & Runtime:** Go Standard Library [BSD-3-Clause]

Bug reports, edge-case findings, and pull requests are welcome. Please keep the scope boundaries above in mind before proposing new archive formats or recursive deletion features.

---

## License

Source code is licensed under the **MIT License** -- see the [`LICENSE`](LICENSE) file for details.
