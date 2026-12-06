# tickle

A sandboxed Tcl 8.6 for Go (Tcl is pronounced "tickle"). Zero dependencies.

tickle follows Tcl 8.6 (the version EDA tools ship): its commands, number syntax
and error messages match `tclsh` 8.6, and Tcl 9 additions are not provided.

- `parse`: Tcl parser with positions (zero-based lines, UTF-16 columns) and error recovery.
- `tickle`: interpreter with step and depth limits, no `exec`, no files or sockets
  except through a host-supplied `Resolver`. Hosts add commands with `Register`.
- `diag`: the diagnostic type the parser reports.

The interpreter runs Tcl 8.6's own test suite (`internal/conformance`, 21,979
passing, the known failures listed in `testdata/tcl-baseline.txt`). Used by [upfparse](https://github.com/jfetkotto/upfparse) for UPF (IEEE 1801).

Licence: BSD 3-Clause. The vendored Tcl tests keep their own licence, see
`internal/conformance/testdata/tcl/NOTICE.md`.
