# AronaUnflatd - FlatBuffer Schema Recovery Tool

![Global Version](https://img.shields.io/badge/dynamic/yaml?url=https%3A%2F%2Fba.pokeguy.dev%2Fcom.nexon.bluearchive%2Fversion.txt&query=%24&prefix=v&style=for-the-badge&logo=nexon&label=Global&color=0099ff)![Japan Version](https://img.shields.io/badge/dynamic/yaml?url=https%3A%2F%2Fba.pokeguy.dev%2Fcom.YostarJP.BlueArchive%2Fversion.txt&query=%24&prefix=v&style=for-the-badge&logo=googleplay&label=Yostar&color=7d3cc8)

[![Go Version](https://img.shields.io/github/go-mod/go-version/arisu-archive/arona-unflatd?style=for-the-badge)](go.mod)
[![Build Status](https://img.shields.io/github/actions/workflow/status/arisu-archive/arona-unflatd/ci.yml?style=for-the-badge)](https://github.com/arisu-archive/arona-unflatd/actions)
[![Coverage Status](https://img.shields.io/codecov/c/github/arisu-archive/arona-unflatd?style=for-the-badge
)](https://codecov.io/gh/arisu-archive/arona-unflatd)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg?style=for-the-badge)](LICENSE)

AronaUnflatd is a specialized tool that reconstructs FlatBuffer schema files (.fbs) from decompiled C# code using advanced static analysis techniques.

## Features

- 🛠️ Converts decompiled C# classes to FlatBuffer schemas
- 🧩 Preserves table structures, fields, and attributes
- 🔄 Reconstructs enum definitions with values
- 🌐 Handles nested tables and union types
- 📂 Processes entire directories recursively
- 📊 Maintains field ordering and type information
- ✅ Validation of generated schemas
- 📈 Verbose logging for debugging

## Installation

Building or installing with Go requires Go 1.25+ (`go 1.25.0` minimum, `toolchain go1.27.5` in `go.mod`) and a native C compiler (CGO is required for the Tree-sitter C# parser).

### From Source

```bash
git clone https://github.com/arisu-archive/arona-unflatd
cd arona-unflatd
CGO_ENABLED=1 go build -o ./tmp/bin/arona-unflatd .
```

If you have [Task](https://taskfile.dev/) installed (`v3.55.0`), you can also build with:

```bash
task build:bin
```

On Windows, `task build:bin` writes `./tmp/bin/arona-unflatd.exe`.

### Go Install

```bash
go install github.com/arisu-archive/arona-unflatd@latest
```

## Usage

### Basic Conversion

```bash
arona-unflatd decompile \
  -i ./decompiled_csharp \
  -o ./schema_output
```

The `--input` (`-i`) path must point to an existing, readable directory. If it is missing, not a directory, or scanning/reading the input tree fails (for example, an unreadable root directory or subdirectory), `decompile` exits with an error naming the failing path without creating `--output` (`-o`) or modifying existing output files. Readable empty input directories still succeed.

### Generated Schema Output

Generated `.fbs` files keep their standalone contract unchanged: all reachable schemas are flattened into the target `--namespace` (default `FlatData`), preserving their existing `include` statements, type definitions, and output filenames so each output directory remains self-contained and directly compilable.

When a reachable schema comes from a named C# namespace different from the target `--namespace` and declares only a single `enum` (no tables, additional enums, or `root_type` declarations), `arona-unflatd` prefixes the generated `.fbs` file with a single FlatBuffers line comment followed by `LF`:

```fbs
// arona-unflatd: source-enum <declaring.namespace.EnumName>
```

The remainder of the generated schema is byte-identical to the standalone output. Local declarations, tables, mixed-declaration files, and global-namespace declarations are emitted without this header comment.

#### Enum Aliases and Byte Types

- **Duplicate enum values**: Enum members are emitted in ascending numeric order. When multiple members in the same enum share a numeric value, only the first member in C# declaration order is written to the `.fbs` file, and a warning is logged for each omitted alias (naming the enum, value, kept member, omitted alias, and source file). No inline comments or sidecar files are added to the generated schema. Downstream generated Go and Python code exposes only the kept member name, so callers referencing an omitted alias must switch to the kept name.
- **Byte and signed-byte mapping**: C# `byte` maps to FlatBuffers `ubyte` (`0`–`255`) and C# `sbyte` maps to FlatBuffers `byte` (`-128`–`127`) across scalar fields, vectors, nullable types (`T?` / `Nullable<T>`), and enum underlying types. In generated Go code, C# `byte` fields change from `int8` to `byte` (`uint8`) while keeping the same 1-byte wire width; if two table fields normalize to the same snake-case name, the type-derived disambiguation suffix can also change.

## Technical Overview

### Parsing Pipeline

1. **Lexical Analysis** - Tree-sitter tokenizes C# source
2. **Concrete Syntax Tree Construction** - Builds a tolerant Tree-sitter C# tree
3. **Pattern Matching** - Extracts relevant declarations with S-expression queries
4. **Schema Recovery** - Applies FlatBuffers-specific inference rules
5. **IDL Generation** - Deterministically renders `.fbs` files

### Key Components

| Component          | Responsibility                          | Tech Stack        |
|---------------------|-----------------------------------------|-------------------|
| Parser Engine       | Syntax tree construction                | Tree-sitter C#    |
| Declaration Extractor | Query capture and node traversal      | Go + C bindings   |
| Recovery Rules      | C# pattern to FBS conversion             | Go rules          |
| Schema Generator    | Deterministic IDL formatting             | Go renderer       |

## Development

Install Go 1.25+ (with `toolchain go1.27.5` declared in `go.mod`), a C compiler (CGO enabled), and [Task](https://taskfile.dev/) (`v3.55.0`). All other Go development tools are pinned in `Taskfile.yml` and invoked via `go run ...@version`.

### Task Commands

```bash
task doctor         # Print active Go and pinned repository tool versions
task build:bin      # Build the CLI into ./tmp/bin
task test           # Run unit tests
task test:cover     # Run race and shuffled tests with coverage.out and function summary
task test:flatc     # Run flatc integration tests (override FLATC=/path/to/flatc)
task fmt            # Format Go files (gci + gofumpt)
task tidy           # Reconcile go.mod and go.sum
task lint           # Verify .golangci.yml and lint default + flatc builds
task vet            # Run go vet across default and flatc builds
task ci             # Run the full local verification suite
task vulncheck      # Run govulncheck against reachable packages
task hooks:install  # Optionally install Lefthook Git hooks
```

Run `task --list` to see all targets (including aliases `task check` for `task ci` and `task test:integration` for `task test:flatc`). Pre-installed tool binaries can override `go run`, for example `task lint GOLANGCI_LINT=golangci-lint`.

## Contributing

We welcome contributions! Please see our [Contribution Guidelines](CONTRIBUTING.md) and:
- Follow Go style guidelines
- Include Ginkgo test coverage
- Update documentation accordingly

## License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

---

**Disclaimer**: This tool requires properly decompiled C# code. Schema recovery accuracy depends on original binary structure preservation during decompilation.
