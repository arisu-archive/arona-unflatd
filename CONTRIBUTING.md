# Contributing Guide

We welcome contributions to AronaUnflatd! Please follow these guidelines to ensure smooth collaboration.

## Development Setup

### Prerequisites
- Go `1.25.0` minimum (module `go` directive in `go.mod`); development toolchain `go1.27.5` (`toolchain` directive in `go.mod`)
- A native C compiler (`gcc` on Linux, MinGW-w64 `gcc` on Windows, `clang` on macOS) — CGO is required by the Tree-sitter C# parser (`CGO_ENABLED=1`)
- [Task](https://taskfile.dev/) `v3.55.0` on `PATH`

All other Go development tools (`golangci-lint`, `lefthook`, `govulncheck`, `actionlint`, `gitleaks`, `editorconfig-checker`, `pinact`) are pinned once in `Taskfile.yml` and invoked via `go run ...@version` using the `go.mod` toolchain. To use a pre-installed binary instead, pass the tool variable (for example, `task lint GOLANGCI_LINT=golangci-lint`).

```bash
git clone https://github.com/arisu-archive/arona-unflatd.git
cd arona-unflatd
task doctor
```

To opt in to repository Git hooks managed by Lefthook:

```bash
task hooks:install
```

### Make to Task Migration

`Taskfile.yml` replaces the former `Makefile`. Update any local scripts using the mapping below:

| Previous Make command | Replacement |
|---|---|
| `make build` | `task build:bin` (outputs `./tmp/bin/arona-unflatd`, or `.exe` on Windows; direct build: `CGO_ENABLED=1 go build -o ./tmp/bin/arona-unflatd .`) |
| `make run` | `task run -- ARGS` (or `go run . ARGS`) |
| `make production/build` | `task build:linux` (native `linux/amd64` stripped build; release archives are built by `.github/workflows/release-please.yml`) |
| `make test` | `task test:cover` (unit tests with `-race`, `-shuffle=on`, `-count=1`, `-coverpkg=./...`, `coverage.out`; fast run without race/coverage: `task test`) |
| `make test/flatc` | `task test:flatc` (alias: `task test:integration`; override binary via `FLATC=/path/to/flatc`) |
| `make tidy` | `task fmt` and `task tidy` |
| `make audit` | `task ci` (alias: `task check`) and `task vulncheck` |
| `make prepare` | Install Task `v3.55.0`; pinned Go tools run through `Taskfile.yml` (`task doctor` prints active versions) |
| `make help` | `task --list` |
| `make push` | Run `task fmt`, `task tidy`, `task ci`, `task vulncheck`, and `git diff --exit-code`, then push manually with `git push` once all checks pass (no push task is provided) |

## Coding Standards

### Style Guidelines
1. **Formatting and Modules**:
   ```bash
   task fmt        # Apply gci + gofumpt via pinned golangci-lint
   task fmt:check  # Fail if any Go file is not formatted
   task tidy       # Reconcile go.mod and go.sum
   task mod:check  # Run go mod verify and go mod tidy -diff
   ```
   Keep module compatibility at `go 1.25.0`; CI verifies that `go build ./...` and `go test -count=1 ./...` pass on Go `1.25.0` with `GOTOOLCHAIN=local`.
2. **Vetting and Linting**:
   ```bash
   task vet   # Run go vet across default and -tags=flatc builds
   task lint  # Verify .golangci.yml and lint default and --build-tags=flatc builds
   ```
3. **Full Local Verification**:
   ```bash
   task ci         # Run build, vet, fmt:check, lint, mod:check, hooks/editorconfig/actions/secrets checks, and test:race
   task vulncheck  # Run govulncheck -test ./... (requires network access)
   ```
   Because CGO requires a native C compiler, local `task ci` and `pre-push` checks verify your host platform only. CI runs native `task ci` across Ubuntu, Windows, and macOS.
4. **Error Handling**:
   ```go
   // Use wrapped errors
   if err := process(); err != nil {
       return fmt.Errorf("process failed: %w", err)
   }
   ```
5. **Documentation**:
   - Document all exported functions
   - Use GoDoc style comments
   - Update `README.md` for user-facing changes

## Testing Practices

### Unit Tests

```bash
task test        # CGO_ENABLED=1 go test -count=1 ./...
task test:race   # Run with -race -shuffle=on -count=1
task test:cover  # Run race/shuffled tests with -coverpkg=./..., coverage.out, and go tool cover -func
```

`go test ./...` executes both standard Go tests and all Ginkgo/Gomega test suites; a global `ginkgo` CLI is not required.

**Requirements**:
- Add a regression test for every behavior change and bug fix
- BDD-style tests using Ginkgo/Gomega
- Table-driven tests for complex logic

**Example Test**:
```go
Describe("Schema Conversion", func() {
    When("processing valid C# files", func() {
        It("should generate correct FBS", func() {
            // Test implementation
        })
    })
})
```

### Integration Tests

- Use `testdata/` directory for golden files
- Compare generated schemas against expected output
- Add parser fixtures for malformed or unusual decompiler output

#### `flatc` Integration Tests

End-to-end schema compilation tests are isolated behind the `flatc` build tag and Ginkgo `flatc` label so `task test`, `task test:race`, `task test:cover`, `task ci`, and Git hooks run without requiring `flatc`.

```bash
# Use flatc from PATH
task test:flatc

# Or specify an explicit flatc binary (also accepts FLATC env var, relative paths, and paths with spaces)
task test:flatc FLATC=/path/to/flatc
```

`task test:integration` is an alias for `task test:flatc`. It runs `go test -race -shuffle=on -count=1 -timeout=15m -v -tags=flatc ./cmd/unflatd -ginkgo.label-filter=flatc -ginkgo.fail-on-empty`, and fails immediately if `FLATC` cannot be found or zero specs match. It regenerates schemas from `cmd/unflatd/testdata/compile/input`, compiles every generated `.fbs` file with `flatc` for both Go and Python, verifies generated table and enum files are non-empty, builds each generated Go enum file, and validates negative rejection cases. CI runs these tests on Ubuntu using pinned `flatc` `25.9.23`.

## Git Hooks

Installing hooks is optional. Running `task hooks:install` enables Lefthook across five lifecycle stages using the pinned Lefthook version in `Taskfile.yml` (via `task hooks:run --`, so no global `lefthook` install is needed as long as `task` is on `PATH`):

- `pre-commit` (parallel): trailing whitespace/merge-conflict check (`git diff --cached --check`), >1 MiB staged file guard (`task files:size:check`), staged secret scan (`task secrets:staged`), `.editorconfig` check on staged files, staged Go formatting (`task fmt:check`), `task vet`, whole-tree `task lint` (default + `flatc`), `task mod:check`, `.golangci.yml` and `lefthook.yml` validation, and `actionlint` / `pinact` workflow checks.
- `commit-msg`: Conventional Commits format check (`task commit-msg`).
- `pre-push` (parallel): local verification gate (`build`, `fmt:check`, `vet`, `lint`, `mod:check`, `hooks:check`, `editorconfig:check`, `actions:lint`, `actions:pin:check`, `secrets:check`, `test:race`).
- `post-merge` / `post-checkout`: runs `go mod download` when `go.mod` or `go.sum` changes. A new worktree skips it, and Go downloads modules on demand.

`git commit` is refused while `task lint` reports findings. The check runs whenever a Go file, `go.mod`, `go.sum`, or `.golangci.yml` is staged and inspects the full working tree, so unstaged work can also block a commit. Set unfinished edits aside with `git stash push --keep-index --include-untracked`, commit, then run `git stash pop`. Merge commits and rebases skip `pre-commit`, while `pre-push` still runs.

## Pull Request Process

1. **Branch Naming**:
   ```bash
   git checkout -b feat/parser-enhancements
   # or
   git checkout -b fix/issue-123
   ```

2. **Commit Messages**:
   ```bash
   git commit -m "feat(parser): add union type support"
   git commit -m "fix(codegen): handle nested tables"
   ```
   Follow [Conventional Commits](https://www.conventionalcommits.org)

3. **PR Guidelines**:
   - Reference related GitHub issues
   - Include test coverage report
   - Update documentation if needed
   - Keep changes focused (+/- 500 lines)

## Review Process

**Maintainers Will Check**:
- [ ] Code quality meets project standards
- [ ] Tests cover all new functionality
- [ ] Documentation is updated
- [ ] No security vulnerabilities (`task vulncheck` clean)
- [ ] Backward compatibility maintained (`go 1.25.0` minimum)

## Security Practices

1. **Vulnerability Reporting**:
   - Follow [SECURITY.md](SECURITY.md) and disclose via private vulnerability reporting / GitHub Security Advisories when enabled.

2. **Dependencies**:
   ```bash
   task mod:check  # Verify dependency integrity and tidy state
   ```

## License

By contributing, you agree to license your work under the [MIT License](LICENSE).

## Need Help?

- Join our [Discussions](https://github.com/arisu-archive/arona-unflatd/discussions)
- File a [GitHub Issue](https://github.com/arisu-archive/arona-unflatd/issues)
