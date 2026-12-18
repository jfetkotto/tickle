# Agent instructions

These rules apply to every coding agent and contributor working in this
repository. The long-term direction is tracked in
[docs/roadmap.md](docs/roadmap.md): read it at the start of every session,
take the next unchecked item, and tick it off when it merges.

tickle is a standalone, sandboxed Tcl library for Go: a parser with
positions and error recovery, an interpreter (including namespaces, traces,
coroutines, TclOO, and its own regular expression engine) and a conformance
harness that runs Tcl's own test files. It must never depend on a host tool
or on any UPF or SystemVerilog code. Hosts such as upfparse register their own
commands through the public API.

Public API is the root package `tickle` (the interpreter), `parse` and `diag`.
Everything else lives under `internal/` and is promoted only when a host needs
it, since a public package cannot be taken back.

## Target version

tickle matches Tcl 8.6 (the `core-8-6-branch` tests, `tclsh` 8.6). Do not add
Tcl 9 or 8.7 features (`lseq`, `const`, `lpop`, `string insert`, `array for`,
...) and do not change an 8.6 behaviour because Tcl 9 differs. The differential
tests skip unless `tclsh` is 8.6; point `TICKLE_TCLSH` at one if the default is
another version. `TCL_FILE=name.test go test ./internal/conformance` runs one
vendored file.

## Git commits

Never add a `Co-Authored-By: Claude ...` trailer (or any other AI-attribution
line, such as "Generated with ...") to commit messages or pull request
descriptions. End the commit message after its last content line.

## Commit messages

Keep commit messages short: a concise, accurate subject line plus at most
1-3 sentences in the body stating what changed. Do not include root-cause
narratives, symptom walkthroughs, or alternatives-considered discussion.

## Branches

Never commit directly to `main` or `devel`. Do each change on its own branch
cut from `devel` and named for the kind of change (`feature/<slug>`,
`bugfix/<slug>`, `perf/<slug>`, `ci/<slug>`, `chore/<slug>`), then merge it
into `devel` with a merge commit (`git merge --no-ff`) once it is ready. One
roadmap item per branch. `main` holds released code only: it receives merges
from `devel` at a release, which is then tagged `v0.x.y-alpha.N`.
Ask before merging, pushing or tagging.

## Writing style

Never use the em-dash character in any output: prose, docs, commit messages,
code comments, all of it. Use a comma, colon, parentheses, or split into two
sentences instead. Use UK spelling (colour, behaviour, initialise).

Doc comments explain why, not just what, and cite the Tcl(n) rule or man page a construct comes from. Do not cite a rule number you have not
confirmed; name the command instead. Fixtures use generic names.

## Invariants (never regress these)

- No public entry point panics, on any input. Every new entry point gets a
  fuzz test.
- Error tolerance: a malformed construct is recorded as a diagnostic and
  recovery happens at the smallest enclosing unit (word, command, script).
  An unclosed brace must not swallow more than it must, and one bad command
  must not hide the next.
- Positions are zero-based lines and UTF-16 columns.
- The interpreter is sandboxed: no `exec`, no file or socket access except
  through the host's `Resolver`. Every evaluation has step and depth limits.
- Diagnostic codes are stable kebab-case strings and are never renamed or
  reused.
- Zero third-party dependencies.

## Baselines

Conformance baselines only change on purpose. Every entry carries a reason;
removing one means a fix landed with its own tests. Never regenerate a
baseline wholesale.

## Before merging

```sh
go build ./... && go vet ./... && go mod tidy -diff && go test ./... -race && test -z "$(gofmt -l .)"
go run honnef.co/go/tools/cmd/staticcheck@latest ./...
```
