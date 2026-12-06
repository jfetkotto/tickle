# Roadmap

- [x] Tcl parser with positions and error recovery, fuzz tests
- [x] Interpreter: values, variables, `expr`, control flow, `proc`, lists, strings, dict, array, regexp (own engine), format, scan, binary, namespaces, traces, coroutines, TclOO, `info`, `interp`, events
- [x] Conformance: Tcl 8.6's test suite, 21,995 passing, 0 failing, baseline in `internal/conformance/testdata/tcl-baseline.txt` and per-test skips in `tcl-skips.txt`
- [ ] Tag `v0.1.0-alpha.1`
- [ ] `clock format`, `clock scan`, `clock add`
- [ ] Vendor more test files (encoding, event, interp, package, source, utf, clock) and add per-test sandbox skips

Not planned: Tcl 9 features, non-BMP characters as surrogate pairs (8.6 counts them as two characters), `exec`, real files and channels, sockets, threads, `zlib`.
