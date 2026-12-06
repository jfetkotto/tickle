# Roadmap

- [x] Tcl parser with positions and error recovery, fuzz tests
- [x] Interpreter: values, variables, `expr`, control flow, `proc`, lists, strings, dict, array, regexp (own engine), format, scan, binary, namespaces, traces, coroutines, TclOO, `info`, `interp`, events
- [x] Conformance: every vendored Tcl test passes (14,272), baseline in `internal/conformance/testdata/tcl-baseline.txt`
- [ ] Tag `v0.1.0-alpha.1`
- [ ] `clock format`, `clock scan`, `clock add` (readings exist), `oo::configurable` property commands
- [ ] Vendor more test files (encoding, event, interp, package, source, utf, clock) and add per-test sandbox skips

Not planned: `exec`, real files and channels, sockets, threads, `zlib`.
