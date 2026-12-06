# tickle

A sandboxed Tcl for Go (Tcl is pronounced "tickle"). Zero dependencies.

- `parse`: Tcl parser with positions (zero-based lines, UTF-16 columns) and error recovery.
- `tickle`: interpreter with step and depth limits, no `exec`, no files or sockets
  except through a host-supplied `Resolver`. Hosts add commands with `Register`.
- `diag`: the diagnostic type the parser reports.

The interpreter passes every vendored test from Tcl's own suite
(`internal/conformance`). Used by [upfparse](https://github.com/jfetkotto/upfparse) for UPF (IEEE 1801).

Licence: BSD 3-Clause. The vendored Tcl tests keep their own licence, see
`internal/conformance/testdata/tcl/NOTICE.md`.
