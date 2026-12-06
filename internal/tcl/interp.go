package tcl

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/jfetkotto/upfparse/diag"
	"github.com/jfetkotto/upfparse/internal/tcl/parse"
)

type scriptT = parse.Script

// Code is a Tcl completion code (Tcl(n) return, catch).
type Code int

const (
	CodeOK Code = iota
	CodeError
	CodeReturn
	CodeBreak
	CodeContinue
)

// Exception is every non-normal completion of a command: an error, or a
// return, break or continue unwinding the stack. It is the error type the
// interpreter's functions return.
type Exception struct {
	Code Code
	// Value is the error message, or the value of a return.
	Value string
	// ReturnCode and Level describe a Return: it ends Level procedures and
	// then completes as ReturnCode.
	ReturnCode Code
	Level      int
	ErrorCode  string
	ErrorInfo  string
	// Pos is where an error was raised, when known.
	Pos diag.Position
}

func (e *Exception) Error() string { return e.Value }

var (
	errBreak    = &Exception{Code: CodeBreak}
	errContinue = &Exception{Code: CodeContinue}
)

func errorf(format string, args ...any) *Exception {
	// Tcl quotes a value in an error message with plain double quotes, without
	// escaping what is inside, so %q is printed as "%s".
	format = strings.ReplaceAll(format, "%q", `"%s"`)
	return &Exception{Code: CodeError, Value: fmt.Sprintf(format, args...), ErrorCode: "NONE"}
}

// Call is what a command function is given: its evaluated arguments and
// where it was written.
type Call struct {
	// Args holds the command name followed by its arguments.
	Args []string
	// Cmd is the parsed command, or nil when the call was made from Go.
	Cmd *parse.Command
	// Pos is the position of the command in its file.
	Pos diag.Position
	// expanded is true when a {*} word means Args no longer line up with the
	// words of Cmd.
	expanded bool
}

// Word returns the parsed word that produced argument i, or nil when it is
// not known (a call from Go, or {*} expansion earlier in the command).
func (c *Call) Word(i int) *parse.Word {
	if c.Cmd == nil || c.expanded || i >= len(c.Cmd.Words) {
		return nil
	}
	return c.Cmd.Words[i]
}

// CmdFunc implements a Tcl command in Go.
type CmdFunc func(in *Interp, c *Call) (string, error)

// Resolver gives the interpreter file access for source. The interpreter has
// no other way to read files.
type Resolver interface {
	// ReadFile returns the contents of path, relative to the file that asked
	// for it (from, which may be empty).
	ReadFile(path, from string) (text, resolved string, err error)
}

// Options configure an interpreter. Zero values select safe defaults.
type Options struct {
	// MaxSteps bounds the number of commands one Eval may run. Default 10 million.
	MaxSteps int
	// MaxDepth bounds nested evaluations (procedure calls, nested scripts).
	// Default 1000, Tcl's own limit.
	MaxDepth int
	// Stdout receives puts output. Default: discarded.
	Stdout io.Writer
	// Stderr receives puts stderr output. Default: discarded.
	Stderr io.Writer
	// Resolver serves source. Default: source fails.
	Resolver Resolver
	// File names the script being run, for positions.
	File string
}

type command struct {
	name string
	fn   CmdFunc
	proc *procDef
	// origin is the qualified name an imported command was imported from.
	origin string
}

type procDef struct {
	name   string
	params []param
	body   string
	ns     *namespace
	// body word position, so errors inside point at the right line.
	bodyPos diag.Position
	file    string
}

type param struct {
	name   string
	def    string
	hasDef bool
}

// Interp is a Tcl interpreter. It is not safe for concurrent use.
type Interp struct {
	opts     Options
	cmds     map[string]*command
	global   *frame
	globalNS *namespace
	cur      *frame
	depth    int
	steps    int
	call     *Call
	file     string

	scriptCache map[*parse.Word]*parse.Script
	textCache   map[string]*parse.Script
	exprCache   map[string]*exprNode

	// Data is free for a host to hang its own state on, such as the UPF model
	// under construction.
	Data any

	// Trace, when set, is called before every command runs.
	Trace func(c *Call)

	procScripts map[*procDef]*scriptT

	lastResult string
	rng        *rngState
}

// New returns an interpreter with the core commands registered.
func New(opts Options) *Interp {
	if opts.MaxSteps <= 0 {
		opts.MaxSteps = 10_000_000
	}
	if opts.MaxDepth <= 0 {
		opts.MaxDepth = 1000
	}
	in := &Interp{
		opts:        opts,
		cmds:        map[string]*command{},
		scriptCache: map[*parse.Word]*parse.Script{},
		textCache:   map[string]*parse.Script{},
		exprCache:   map[string]*exprNode{},
		file:        opts.File,
	}
	in.globalNS = newNamespace("::", nil)
	in.global = &frame{vars: in.globalNS.vars, ns: in.globalNS, nsFrame: true}
	in.cur = in.global
	registerCore(in)
	registerMathCommands(in)
	for k, v := range map[string]string{
		"platform": "unix", "os": "Linux", "osVersion": "0", "machine": "x86_64",
		"byteOrder": "littleEndian", "wordSize": "8", "pointerSize": "8",
		"pathSeparator": ":", "engine": "upfparse", "threaded": "0", "user": "user",
	} {
		_ = in.SetVar("tcl_platform("+k+")", v)
	}
	_ = in.SetVar("tcl_library", "/usr/share/tcl")
	_ = in.SetVar("tcl_version", "9.0")
	_ = in.SetVar("tcl_patchLevel", "9.0.0")
	return in
}

// Register adds or replaces a command.
func (in *Interp) Register(name string, fn CmdFunc) {
	key, _ := in.defineKey(name)
	in.cmds[key] = &command{name: name, fn: fn}
}

// Commands returns the names of the defined commands, sorted.
func (in *Interp) Commands() []string {
	var out []string
	for n := range in.cmds {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Resolver returns the interpreter's file resolver, which is never nil: when
// the host gave none it returns one that refuses every read.
func (in *Interp) Resolver() Resolver {
	if in.opts.Resolver == nil {
		return refuseResolver{}
	}
	return in.opts.Resolver
}

type refuseResolver struct{}

func (refuseResolver) ReadFile(path, from string) (string, string, error) {
	return "", "", errorf("no such file or directory")
}

// File is the file being evaluated.
func (in *Interp) File() string { return in.file }

// CurrentCall is the command being run, or nil outside a command.
func (in *Interp) CurrentCall() *Call { return in.call }

// Eval evaluates text as a script in the current frame.
func (in *Interp) Eval(text string) (string, error) {
	s, err := in.parseText(text, in.file, 0, 0)
	if err != nil {
		return "", err
	}
	return in.evalScript(s)
}

// Run evaluates text as a top-level script: a return that reaches the top
// completes normally with its value. A break or continue that escapes is
// returned as an Exception with that code, as Tcl_Eval reports it.
func (in *Interp) Run(text string) (string, error) {
	r, err := in.Eval(text)
	return in.topLevel(r, err)
}

func (in *Interp) topLevel(r string, err error) (string, error) {
	e, ok := err.(*Exception)
	if !ok {
		return r, err
	}
	switch e.Code {
	case CodeReturn:
		switch e.ReturnCode {
		case CodeOK:
			return e.Value, nil
		case CodeError:
			return "", &Exception{Code: CodeError, Value: e.Value, ErrorCode: orNone(e.ErrorCode), ErrorInfo: e.ErrorInfo, Pos: e.Pos}
		}
		return "", &Exception{Code: e.ReturnCode, Value: e.Value}
	}
	return r, err
}

// RunFile is EvalFile with the top-level rules of Run.
func (in *Interp) RunFile(file, text string) (string, error) {
	r, err := in.EvalFile(file, text)
	return in.topLevel(r, err)
}

// EvalFile evaluates text as the contents of file, so positions refer to it.
func (in *Interp) EvalFile(file, text string) (string, error) {
	saved := in.file
	in.file = file
	defer func() { in.file = saved }()
	s, err := in.parseText(text, file, 0, 0)
	if err != nil {
		return "", err
	}
	return in.evalScript(s)
}

// Result is the result of the last command, as Tcl's interp result.
func (in *Interp) Result() string { return in.lastResult }

// parseText parses text, returning a Tcl style error for the first syntax
// problem. Parsed scripts are cached by text when they carry no position
// offset.
func (in *Interp) parseText(text, file string, line, char int) (*parse.Script, error) {
	key := ""
	cacheable := line == 0 && char == 0 && file == in.file
	if cacheable {
		key = text
		if s, ok := in.textCache[key]; ok {
			return s, nil
		}
	}
	s, ds := parse.ParseAt(file, text, line, char)
	if len(ds) > 0 {
		return nil, in.syntaxError(ds[0])
	}
	if cacheable {
		if len(in.textCache) > 4096 {
			in.textCache = map[string]*parse.Script{}
		}
		in.textCache[key] = s
	}
	return s, nil
}

func (in *Interp) syntaxError(d diag.Diagnostic) error {
	return &Exception{Code: CodeError, Value: tclSyntaxMessage(d.Message), ErrorCode: "NONE", Pos: d.Range}
}

// tclSyntaxMessage turns the parser's wording into Tcl's, where they differ.
func tclSyntaxMessage(m string) string {
	switch m {
	case "missing close-quote":
		return `missing "`
	case "missing close-bracket":
		return "missing close-bracket"
	}
	return m
}

// scriptFor returns the parsed form of argument i of c when it is a braced
// word (so positions stay accurate), else parses the argument text.
func (in *Interp) scriptFor(c *Call, i int) (*parse.Script, error) {
	text := c.Args[i]
	if w := c.Word(i); w != nil && w.Kind == parse.Braced {
		if s, ok := in.scriptCache[w]; ok {
			return s, nil
		}
		s, ds := parse.ParseAt(in.file, text, w.InnerPos.Line, w.InnerPos.Character)
		if len(ds) > 0 {
			return nil, in.syntaxError(ds[0])
		}
		in.scriptCache[w] = s
		return s, nil
	}
	return in.parseText(text, in.file, 0, 0)
}

// evalBody evaluates argument i of c as a script.
func (in *Interp) evalBody(c *Call, i int) (string, error) {
	s, err := in.scriptFor(c, i)
	if err != nil {
		return "", err
	}
	return in.evalScript(s)
}

func (in *Interp) evalScript(s *parse.Script) (string, error) {
	if in.depth >= in.opts.MaxDepth {
		return "", errorf("too many nested evaluations (infinite loop?)")
	}
	in.depth++
	defer func() { in.depth-- }()
	result := ""
	for _, cmd := range s.Commands {
		r, err := in.evalCommand(cmd)
		if err != nil {
			return r, err
		}
		result = r
	}
	return result, nil
}

// tick counts one unit of work against MaxSteps. Commands and loop
// iterations both tick, so a loop with an empty body still terminates.
func (in *Interp) tick() error {
	in.steps++
	if in.steps > in.opts.MaxSteps {
		return errorf("step limit exceeded")
	}
	return nil
}

func (in *Interp) evalCommand(cmd *parse.Command) (string, error) {
	if err := in.tick(); err != nil {
		return "", err
	}
	args := make([]string, 0, len(cmd.Words))
	expanded := false
	for _, w := range cmd.Words {
		v, err := in.evalWord(w)
		if err != nil {
			return "", in.annotate(err, cmd)
		}
		if w.Expand {
			expanded = true
			elems, lerr := SplitList(v)
			if lerr != nil {
				return "", in.annotate(lerr, cmd)
			}
			args = append(args, elems...)
			continue
		}
		args = append(args, v)
	}
	if len(args) == 0 {
		return "", nil
	}
	call := &Call{Args: args, Cmd: cmd, Pos: cmd.Pos, expanded: expanded}
	r, err := in.invoke(call)
	if err != nil {
		return r, in.annotate(err, cmd)
	}
	in.lastResult = r
	return r, nil
}

// annotate records the position of the command an error came out of, once.
func (in *Interp) annotate(err error, cmd *parse.Command) error {
	if e, ok := err.(*Exception); ok && e.Code == CodeError && e.Pos == (diag.Position{}) {
		e.Pos = cmd.Pos
	}
	return err
}

// Call invokes a command by name from Go.
func (in *Interp) Call(args ...string) (string, error) {
	return in.invoke(&Call{Args: args})
}

func (in *Interp) invoke(c *Call) (string, error) {
	name := c.Args[0]
	cmd, _, ok := in.findCmd(name)
	if !ok {
		if u, ok := in.cmds["unknown"]; ok {
			c = &Call{Args: append([]string{"unknown"}, c.Args...), Cmd: c.Cmd, Pos: c.Pos, expanded: true}
			cmd = u
		} else {
			return "", errorf("invalid command name %q", name)
		}
	}
	if in.Trace != nil {
		in.Trace(c)
	}
	saved := in.call
	in.call = c
	defer func() { in.call = saved }()
	if cmd.proc != nil {
		return in.callProc(cmd.proc, c)
	}
	return cmd.fn(in, c)
}

// evalWord computes the value of one word: its literal text and the results
// of its substitutions.
func (in *Interp) evalWord(w *parse.Word) (string, error) {
	if len(w.Parts) == 1 {
		if l, ok := w.Parts[0].(*parse.Literal); ok {
			return l.Text, nil
		}
	}
	return in.evalParts(w.Parts)
}

func (in *Interp) evalParts(parts []parse.Part) (string, error) {
	var sb strings.Builder
	for _, p := range parts {
		s, err := in.evalPart(p)
		if err != nil {
			return "", err
		}
		sb.WriteString(s)
	}
	return sb.String(), nil
}

func (in *Interp) evalPart(p parse.Part) (string, error) {
	switch p := p.(type) {
	case *parse.Literal:
		return p.Text, nil
	case *parse.VarRef:
		name := p.Name
		if p.HasIndex {
			idx, err := in.evalParts(p.Index)
			if err != nil {
				return "", err
			}
			name += "(" + idx + ")"
		}
		return in.GetVar(name)
	case *parse.CommandSub:
		r, err := in.evalScript(p.Script)
		// break, continue and return inside [..] propagate as they are.
		return r, err
	case *parse.QuotedString:
		return in.evalParts(p.Parts)
	}
	return "", nil
}
