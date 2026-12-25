# AGENTS.md

This document provides a comprehensive overview of the `k8s-object-diff-go` project structure, its purpose, functionality, package architecture, and development conventions for AI agents and developers.

---

## 1. Project Purpose & Overview

**`k8s-object-diff-go`** (CLI binary name: **`objdiff`**) is a specialized diff tool designed for Kubernetes YAML manifest files.

Standard text diff tools compare files line-by-line, which often yields messy or confusing results when comparing multi-document Kubernetes YAML files where resources might be ordered differently or separated arbitrarily.

`objdiff` solves this problem by:
1. Parsing Kubernetes resource manifests into individual objects.
2. Identifying each resource by its unique **Object ID**: `<apiVersion><sep><kind><sep><namespace><sep><name>` (default separator: `>`).
3. Matching resources between left and right inputs regardless of document ordering.
4. Categorizing changes into **`add`**, **`change`**, or **`destroy`**.
5. Rendering unified diffs in various structured formats (Text, YAML, JSON/ID lists, Markdown summaries).

---

## 2. Key Features

- **Order-Independent Comparison**: Matches resources by Object ID (`apiVersion>kind>namespace>name`), ignoring their physical position in the YAML file.
- **Multiple Output Formats (`-o / --out`)**:
  - `text`: Standard unified diff format with optional color and summary annotations.
  - `yaml`: Array of structured diff objects containing ID, diff string, diff type (`add`, `change`, `destroy`), and object content.
  - `id`: Diff formatted at the Object ID level.
  - `idlist`: Lists all Object IDs found in the inputs.
  - `markdown`: Rich Markdown output with collapsible `<details>` blocks for diffs and summary tables, suitable for PR comments or CI reports.
  - `template`: Formats diff output using custom Go templates specified via `--template` (`-T`) powered by Go `text/template` and Sprig functions.
- **Custom Differ Integration (`-x / --diff-cmd` or `OBJDIFF_DIFF_CMD`)**: Uses a built-in diff engine based on `sergi/go-diff` by default, but allows executing external diff tools (e.g. `diff`).
- **Flexible Input Handling**: Supports stdin (`-`), custom Object ID separators (`-d`), custom context line count (`-C`), label overrides (`-L`), and tolerates duplicate map keys (`--allow-duplicate-key`).
- **Filtering Capabilities**:
  - Regular expression line filtering (`-i / --ignore-matching-lines`).
  - Field deletion via path or yq expressions (`-f / --ignore-field`).
  - Label key deletion (`-l / --ignore-label`) and annotation key deletion (`-a / --ignore-annotation`).
  - Convenient flags to ignore `metadata.managedFields` (`-m`) and `status` (`-s`).
- **MCP Server Support (`--mcp`)**: Runs as a Model Context Protocol server exposing `diff_k8s_manifests` over stdio for AI agent workflows.
- **Standard Exit Codes**: Exits with `0` when inputs are identical, `1` when diffs exist (unless `--success` is specified), and `2` on error.

---

## 3. Package Architecture & Directory Structure

```
.
├── cmd/
│   └── objdiff/            # CLI binary main entry point
├── config/                 # Command-line configuration, runner, MCP server, output formatting modes, and help doc generator
│   └── help.tmpl           # Embedded Markdown template source for CLI help and documentation
├── internal/               # Core domain logic, object parsing, diff calculations, yq/line filtering, and marshaling
├── version/                # Version string definition
├── tests/                  # Test data and fixtures for diff comparison (golden tests)
├── bin/                    # Helper shell scripts (build, README generation, licensing, linting, MCP inspector check)
├── .mise.toml              # Development tool versions and task automation (build, lint, test, etc.)
└── go.mod                  # Go module definition and dependencies
```

### Architecture & Processing Pipeline

```mermaid
flowchart TD
    subgraph Inputs["1. Inputs & Entry Points"]
        CLI["CLI (`cmd/objdiff`)<br/>`objdiff [flags] left.yml right.yml`"]
        MCP["MCP Server (`config/mcp.go`)<br/>Tool: `diff_k8s_manifests`"]
    end

    subgraph Config["2. Orchestration (`config/run.go`)"]
        Runner["config.Run / runWithReadersAndLabels"]
    end

    subgraph Pipeline["3. Ingestion & Filtering (`internal/`)"]
        direction TB
        LIn["Left Input YAML"] --> LLoad["LoadObjects (`load.go`)"]
        RIn["Right Input YAML"] --> RLoad["LoadObjects (`load.go`)"]
        
        LLoad --> LYq["YqFilter (`yq_filter.go`)<br/>(fields, labels, annotations)"]
        RLoad --> RYq["YqFilter (`yq_filter.go`)<br/>(fields, labels, annotations)"]
        
        LYq --> LLine["LineFilter (`filter.go`)"]
        RYq --> RLine["LineFilter (`filter.go`)"]
        
        LLine --> LMap["Left ObjectMap<br/>(keyed by Object ID)"]
        RLine --> RMap["Right ObjectMap<br/>(keyed by Object ID)"]
    end

    subgraph Pairing["4. Pairing & Diffing (`internal/`)"]
        PairMap["ObjectPairMap (`pair.go`)<br/>Link objects by Object ID"]
        LMap --> PairMap
        RMap --> PairMap
        
        DiffBuilder["ObjectDiffBuilder (`diff.go`)"]
        PairMap --> DiffBuilder
        
        DifferEngine["Differ Engine (`diffmatchpatch.go` / `diff.go`)<br/>- Built-in (sergi/go-diff)<br/>- External Process (-x / OBJDIFF_DIFF_CMD)"]
        DifferEngine --> DiffBuilder
        
        DiffResults["ObjectDiff Collection<br/>(add / change / destroy / unchange)"]
        DiffBuilder --> DiffResults
    end

    subgraph Rendering["5. Output Formatting (`config/mode.go`)"]
        Printer["diffPrinter.print()"]
        DiffResults --> Printer
        
        OutText["Text Mode (`-o text`)<br/>Unified diff with color/summary"]
        OutYAML["YAML Mode (`-o yaml`)<br/>Structured diff objects array"]
        OutID["ID / IDList Mode (`-o id / idlist`)<br/>Object ID level diffs & lists"]
        OutMD["Markdown Mode (`-o markdown`)<br/>Collapsible &lt;details&gt; summary"]
        OutTemplate["Template Mode (`-o template`)<br/>Custom Go template via `--template`"]
        
        Printer --> OutText
        Printer --> OutYAML
        Printer --> OutID
        Printer --> OutMD
        Printer --> OutTemplate
    end

    CLI --> Runner
    MCP --> Runner
    Runner --> Pipeline
    PairMap --> DiffBuilder
```

### Object Pairing & Diff Type Decision Logic

```mermaid
flowchart TD
    Start["Evaluate each Object ID across Left and Right"] --> CheckLeft{"Left Object exists?"}
    
    CheckLeft -- No --> CheckRightAdd{"Right Object exists?"}
    CheckRightAdd -- Yes --> DiffAdd["DiffType: <b>add</b> (created)"]
    CheckRightAdd -- No --> Skip["Skip (Missing)"]
    
    CheckLeft -- Yes --> CheckRight{"Right Object exists?"}
    CheckRight -- No --> DiffDestroy["DiffType: <b>destroy</b> (deleted)"]
    CheckRight -- Yes --> CalcDiff["Execute Differ Engine on Bodies"]
    
    CalcDiff --> HasDiff{"Diff string non-empty?"}
    HasDiff -- Yes --> DiffChange["DiffType: <b>change</b> (updated)"]
    HasDiff -- No --> DiffUnchange["DiffType: <b>unchange</b> (identical, skipped in diff output)"]
```

### Key Packages & Responsibilities

#### 1. `cmd/objdiff`
- [main.go](cmd/objdiff/main.go): Parses CLI flags using `spf13/pflag` and `berquerant/structconfig`, handles stdin resolution, executes `config.Run` or starts MCP server, renders flag usage in markdown code blocks, and manages process exit codes.

#### 2. `config`
- [config.go](config/config.go): Defines `Config` struct, output modes (`OutModeText`, `OutModeYaml`, etc.), and instantiates built-in or external differ engines.
- [mcp.go](config/mcp.go), [mcp_schema.go](config/mcp_schema.go): Implements MCP server running over stdio, registering the `diff_k8s_manifests` tool with normalized single-type `anyOf` JSON schemas and executing diff calculations with parameter overrides.
- [help.go](config/help.go), [help.tmpl](config/help.tmpl): Builds structured markdown documentation and CLI help texts using `text/template` and `//go:embed`.
- [run.go](config/run.go): Orchestrates the end-to-end execution flow — loading objects from left/right sources into map structures, applying line/yq filters, calculating pairs, and initializing diff printing.
- [mode.go](config/mode.go): Implements `diffPrinter`, formatting diff results for each supported output mode (text, YAML, markdown, ID summaries).
- [template.go](config/template.go): Implements custom Go template rendering (`-o template`) with bounded hermetic Sprig functions and `@file` resolution.

#### 3. `internal`
- [object.go](internal/object.go): Defines `ObjectHeader` (`APIVersion`, `Kind`) and `ObjectMeta` (`Namespace`, `Name`), `Object`, and the logic to generate an Object ID string.
- [load.go](internal/load.go): Scans multi-document YAML inputs into raw Go maps/structures and converts them into typed Kubernetes `Object` instances.
- [yaml.go](internal/yaml.go): Handles YAML encoding, decoding, and normalization using `goccy/go-yaml`.
- [pair.go](internal/pair.go): Manages `ObjectPair` and `ObjectPairMap`, linking left and right objects by ID and identifying diff types (`add`, `change`, `destroy`).
- [diff.go](internal/diff.go): Defines the `Differ` interface, `ObjectDiffBuilder`, and unified diff line parsing/rendering.
- [diffmatchpatch.go](internal/diffmatchpatch.go): Implements `DMPDiffer` wrapping `github.com/sergi/go-diff/diffmatchpatch`.
- [filter.go](internal/filter.go): Provides regex-based line filtering (`LineFilter`) ignoring matching lines.
- [yq_filter.go](internal/yq_filter.go): Evaluates YAML transformation expressions using `mikefarah/yq/v4` (`YqFilter`) to ignore fields, labels, and annotations.
- [color.go](internal/color.go), [map.go](internal/map.go), [string.go](internal/string.go): Auxiliary utilities for ANSI terminal color styling, map processing, and string handling.

#### 4. `version`
- [version.go](version/version.go): Stores the application version string.

---

## 4. Dependencies

Primary dependencies declared in `go.mod`:
- **`github.com/goccy/go-yaml`**: High-performance YAML parser/encoder supporting flexible options (e.g. duplicate map key tolerance).
- **`github.com/sergi/go-diff`**: Go implementation of diff-match-patch for textual line/character diff calculations.
- **`github.com/Masterminds/sprig/v3`**: Comprehensive template functions library enabling string manipulation, YAML/JSON conversion, and list/dict processing in custom Markdown templates.
- **`github.com/spf13/pflag`**: POSIX-compliant command-line flag parsing.
- **`github.com/berquerant/structconfig`**: Struct-based configuration binding and environment variable resolution.
- **`github.com/mikefarah/yq/v4`**: Expression-based YAML filtering for ignoring fields, labels, and annotations.
- **`github.com/modelcontextprotocol/go-sdk`**: MCP server implementation exposing tools over stdio.
- **`github.com/stretchr/testify`**: Testing framework assertions (`assert`, `require`).

---

## 5. Development & Testing Workflow

### Prerequisites
- [mise](https://mise.jdx.dev/) (manages Go `1.27.5`, `golangci-lint`, `node`, `@modelcontextprotocol/inspector`, `shellcheck`, and `shfmt` via `.mise.toml`)

### Development Commands (`.mise.toml`)

| Command | Action |
| :--- | :--- |
| `mise run build` | Builds binary to `dist/objdiff` via `./bin/build.sh` |
| `mise run test` | Runs unit tests with `-cover -race` across all packages |
| `mise run lint` | Runs `check-licenses`, `check-readme`, `vet`, `golangci-lint`, `shell-lint`, and `check-mcp-inspector` |
| `mise run check-mcp-inspector` | Verifies `dist/objdiff --mcp` passes `@modelcontextprotocol/inspector --strict` with 0 errors and 0 warnings |
| `mise run shell-lint` | Runs `shellcheck` and `shfmt -i 2 -ci -d` on tracked `*.sh` scripts |
| `mise run fmt` | Formats Go files (`go fmt ./...`) and shell scripts (`./bin/lint.sh fmt`) |
| `mise run golden` | Updates golden test files using `go test -update` across `config` and `cmd/objdiff` |
| `mise run readme` | Generates `README.md` via `./bin/readme.sh` |
| `mise run check-readme` | Checks that `README.md` is up to date without diff |
| `mise run notice` | Generates third-party license notice report (`NOTICE`) via `./bin/license.sh report` |
| `mise run check-licenses` | Checks that `NOTICE` is up to date without diff and validates licenses |
| `mise run check-actions-lock` | Verifies `.github/workflows/actions.lock` via `gh actions-lock --verify` |
| `mise run bench` | Runs benchmark tests in `config/` and reports stats |
| `mise run` / `mise run check` | Runs `lint`, `test`, and `build` |

### Running Tests
To run unit and integration tests:
```bash
mise run test
```

To update golden test files after intentional changes to output format or help doc:
```bash
mise run golden
```

---

## 6. Guidelines for AI Agents

When working on this codebase:
1. **Maintain Clean Package Boundaries**: Keep YAML parsing logic within `internal/yaml.go`, diff generation inside `internal/diff.go`, help documentation logic in `config/help.go` and `config/help.tmpl`, and output rendering within `config/mode.go`.
2. **Preserve Exit Status Contract**: Exit status `0` means identical inputs; `1` means diffs found; `2` means error occurred (unless `--success` is toggled).
3. **Verify Lint & Tests**: Always run `mise run test` and `mise run lint` after making changes. Ensure zero lint warnings or test regressions.
4. **Golden Files & Documentation**: If output formatting or CLI help is updated, update golden test files via `mise run golden` and regenerate `README.md` via `mise run readme`.
5. **License Integrity**: If new dependencies are added to `go.mod`, update the third-party licenses report via `mise run notice` (or `./bin/license.sh report > NOTICE`) and verify with `mise run check-licenses`.
6. **Golden Test Structure**: When adding new E2E test cases under `tests/<case-name>/`, provide `left.yml`, `right.yml`, optional `arg.txt` (newline-delimited if multi-line, otherwise space-separated), optional `env.txt`, and optional `template.tmpl` (for `-T` / `--template` cases), then generate expected golden outputs (`.id`, `.idlist`, `.txt`, `.yml`, `.md`, or `.template`) using `mise run golden`.
7. **Preserve Security & Resource-Limit Invariants**: Several defensive guardrails are enforced directly in code and must not be weakened or bypassed when modifying or extending features:
   - **Template / Sprig (`config/template.go`)**: `safeSprigFuncMap()` must remain based on `sprig.HermeticTxtFuncMap()` with `env`, `expandenv`, and `randInt` deleted, and amplification-prone functions (`repeat`/`indent`/`nindent` capped at `maxTemplateRepeatBytes`, `until`/`untilStep`/`seq` capped at `maxTemplateUntilCount`) must stay bounded. Template file reads (`@file`) are capped at `maxTemplateFileBytes` (1MB).
   - **MCP Mode (`config/mcp.go`, `config/run.go`)**: Always force `cfg.DiffCommand = ""` (builtin differ only — never inherit `--diff-cmd` / `OBJDIFF_DIFF_CMD`), disable `@file` template references (`allowTemplateFile: !c.MCP`), and bound rendered output via `limitedBuffer` (`maxMCPOutputBytes`, 50MB).
   - **yq Sandboxing (`internal/yq_filter.go`)**: Keep `DisableEnvOps = true`, `DisableFileOps = true`, `EnableSystemOps = false`, and the `allowedDeletePathOps` AST allowlist for `del(...)` expressions.
   - **YAML Ingestion (`internal/yaml.go`)**: Keep `maxManifestReadLimit` (50MB) enforced via `io.LimitReader`.
   - **Markdown Output (`config/mode.go`)**: Keep `escapeMarkdownHTML`, `sanitizeMarkdownTitle`, and dynamic `markdownCodeFence` with a guaranteed newline before closing fences.
   - **External Differ (`internal/diff.go`)**: Keep `--` before temporary file arguments and create temp files with `0600` (`O_EXCL`) inside `os.MkdirTemp`.

