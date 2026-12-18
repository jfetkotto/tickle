package tickle

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jfetkotto/tickle/diag"
	"github.com/jfetkotto/tickle/parse"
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
	// Stack is the errorstack, and stackStarted says it has begun.
	Stack        []string
	stackStarted bool
	stackLogged  bool
	// HasCode is set when ErrorCode was given, even if empty.
	HasCode bool
	// Extra holds further option pairs given to return.
	Extra []string
	// Line is the line, within the innermost script being run, of the command
	// the error came from. Loops and procedures use it in their trace lines.
	Line int
	// started is set once errorInfo is in progress (Tcl's ERR_IN_PROGRESS),
	// and skipLog when the next command to see the error must not log itself
	// (ERR_ALREADY_LOGGED), as after "error msg info".
	started, skipLog bool
	// loggedUnit is the unit (see Interp.unit) in which a command has already
	// been recorded for this error, so commands compiled into the same unit
	// do not record it again.
	loggedUnit int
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
	// inline is true for a command Tcl compiles into its caller's bytecode, so
	// scripts it runs belong to the caller's unit for error traces.
	inline bool
	// expanded is true when a {*} word means Args no longer line up with the
	// words of Cmd.
	expanded bool
	// words, when set, gives the parsed word of each argument even after {*}
	// expansion of a braced literal.
	words []*parse.Word
}

// Word returns the parsed word that produced argument i, or nil when it is
// not known (a call from Go, or {*} expansion earlier in the command).
func (c *Call) Word(i int) *parse.Word {
	if c.words != nil {
		if i < len(c.words) {
			return c.words[i]
		}
		return nil
	}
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
	// link is the command the import pointed at, kept so the import still
	// works while its delete traces run after the origin has gone.
	link  *command
	dying bool
	// alias and ensemble mark commands made by interp alias and namespace
	// ensemble create.
	alias    *aliasDef
	ensemble *ensembleDef
	// ctraces and etraces are the command and execution traces.
	ctraces, etraces []*execTrace
	// onDelete runs when the command is deleted.
	onDelete func()
	dead     bool // deleted by rename to {}
	coro     *coro
	ooObj    *ooObject
	ooKind   string
}

type aliasDef struct{}

type procDef struct {
	// skip is the number of words after the command name that are not
	// arguments (the lambda of apply).
	skip   int
	name   string
	params []param
	body   string
	// abs is set when the body is a literal in a script with a known
	// location; lambda is the lambda expression of an apply.
	abs    bool
	lambda string
	method bool
	ns     *namespace
	// body word position, so errors inside point at the right line.
	bodyPos diag.Position
	conts   []int
	file    string
}

type param struct {
	name   string
	def    string
	hasDef bool
}

// Interp is a Tcl interpreter. It is not safe for concurrent use.
type Interp struct {
	// stepTraces are the execution traces of the commands being run that
	// have enterstep or leavestep operations.
	stepTraces [][]*execTrace

	// okExtra holds the extra options of a return that completed normally,
	// for catch and try to report.
	okExtra []string

	// unit identifies the compiled unit being run (a procedure body, or the
	// script of eval, uplevel and the like), and unitBase the line it started
	// on. Error traces record each failing command once per unit.
	unit, nextUnit, unitBase int
	// lastLine is the line of the error logged most recently.
	lastLine int

	opts       Options
	cmds       map[string]*command
	global     *frame
	globalNS   *namespace
	cur        *frame
	depth      int
	steps      int
	cmdCount   int
	scriptFile string
	errorStack []string
	cframes    []*cmdFrame
	execFrame  *frame
	execProc   *procDef
	execLambda string
	call       *Call
	file       string

	scriptCache map[*parse.Word]*parse.Script
	textCache   map[string]*parse.Script
	exprCache   map[exprKey]*exprNode

	// Data is free for a host to hang its own state on, such as the UPF model
	// under construction.
	Data any

	// Trace, when set, is called before every command runs.
	Trace func(c *Call)

	procScripts map[*procDef]*scriptT

	lastResult   string
	litPos       map[string]litLoc
	child        *childState
	curCoro      *coro
	pkg          *pkgState
	ev           *eventState
	sysEncoding  string
	oo           *ooState
	forceCmd     *command
	tailOut      *tailcallInfo
	nextOO       *ooCall
	stringDirect bool // cmdString runs for the tcl::string command itself
	rng          *rngState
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
		exprCache:   map[exprKey]*exprNode{},
		file:        opts.File,
		scriptFile:  opts.File,
		litPos:      map[string]litLoc{},
	}
	in.globalNS = newNamespace("::", nil)
	in.global = &frame{vars: in.globalNS.vars, ns: in.globalNS, nsFrame: true}
	in.cur = in.global
	in.execFrame = in.global
	registerCore(in)
	registerMathCommands(in)
	registerCoro(in)
	in.Register("package", cmdPackage)
	registerEvents(in)
	in.registerOO()
	for _, sub := range infoSubs {
		sub := sub
		in.Register("tcl::info::"+sub, func(in *Interp, c *Call) (string, error) {
			return cmdInfo(in, &Call{Args: append([]string{"info", sub}, c.Args[1:]...), Cmd: c.Cmd, Pos: c.Pos})
		})
	}
	registerEncoding(in)
	registerTime(in)
	for k, v := range map[string]string{
		"platform": "unix", "os": "Linux", "osVersion": "0", "machine": "x86_64",
		"byteOrder": "littleEndian", "wordSize": "8", "pointerSize": "8",
		"pathSeparator": ":", "engine": "tickle", "threaded": "0", "user": "user",
	} {
		_ = in.SetVar("tcl_platform("+k+")", v)
	}
	_ = in.SetVar("tcl_library", "/usr/share/tcl")
	_ = in.SetVar("tcl_interactive", "0")
	_ = in.SetVar("tcl_pkgPath", "")
	_ = in.SetVar("auto_path", "/usr/share/tcl")
	registerLib(in)
	in.lookup("env", true).isArray = true
	in.lookup("env", true).arr = map[string]string{}
	_ = in.SetVar("tcl_version", "8.6")
	_ = in.SetVar("tcl_patchLevel", "8.6.18")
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
	defer in.pushFrame("eval", "")()
	s, err := in.parseText(text, in.file, 0, 0)
	if err != nil {
		return "", err
	}
	return in.evalScriptUnit(s)
}

// evalBare evaluates text without a script frame of its own.
func (in *Interp) evalBare(text string) (string, error) {
	s, err := in.parseText(text, in.file, 0, 0)
	if err != nil {
		return "", err
	}
	return in.evalScriptUnit(s)
}

// Run evaluates text as a top-level script: a return that reaches the top
// completes normally with its value. A break or continue that escapes is
// returned as an Exception with that code, as Tcl_Eval reports it.
func (in *Interp) Run(text string) (string, error) {
	typ := "eval"
	if in.file != "" {
		typ = "source"
	}
	defer in.pushFrame(typ, in.file)()
	s, err := in.parseText(text, in.file, 0, 0)
	if err != nil {
		return "", err
	}
	r, err := in.evalScriptUnit(s)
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
	defer in.pushFrame("source", file)()
	s, err := in.parseText(text, file, 0, 0)
	if err != nil {
		return "", err
	}
	return in.evalScriptUnit(s)
}

// EvalCommand evaluates one command that the host has already parsed, such as
// an element of Script.Commands from parse.Parse. It is for a host that runs a
// file command by command, to carry on after one fails, without having each
// command parsed again. cmd must not be changed afterwards. Call it from a
// command run by EvalFile, so that cmd's positions are in the current file.
func (in *Interp) EvalCommand(cmd *parse.Command) (string, error) {
	if cmd == nil {
		return "", nil
	}
	return in.evalScriptUnit(&parse.Script{Commands: []*parse.Command{cmd}, Pos: cmd.Pos, BaseLine: cmd.Pos.Line})
}

// evalSourceAt evaluates text that sits at a known place in a file, as the
// literal body of "interp eval" does, so its frames report that place.
func (in *Interp) evalSourceAt(file, text string, line, char int, conts []int) (string, error) {
	saved := in.file
	in.file = file
	defer func() { in.file = saved }()
	defer in.pushFrame("source", file)()
	s, err := in.parseTextAt(text, file, line, char, conts)
	if err != nil {
		return "", err
	}
	return in.evalScriptUnit(s)
}

// Result is the result of the last command, as Tcl's interp result.
func (in *Interp) Result() string { return in.lastResult }

// parseText parses text, returning a Tcl style error for the first syntax
// problem. Parsed scripts are cached by text when they carry no position
// offset.
func (in *Interp) parseText(text, file string, line, char int) (*parse.Script, error) {
	return in.parseTextAt(text, file, line, char, nil)
}

func (in *Interp) parseTextAt(text, file string, line, char int, conts []int) (*parse.Script, error) {
	key := ""
	cacheable := line == 0 && char == 0 && file == in.file
	if cacheable {
		key = text
		if s, ok := in.textCache[key]; ok {
			return s, nil
		}
	}
	s, ds := parse.ParseAtConts(file, text, line, char, conts)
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
		s, ds := parse.ParseAtConts(in.file, text, w.InnerPos.Line, w.InnerPos.Character, w.Conts)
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
	if w := c.Word(i); w == nil || w.Kind != parse.Braced {
		// A script that was written literally earlier and has only been
		// passed along keeps the place it was written.
		if loc, ok := in.litPos[c.Args[i]]; ok && len(c.Args[i]) > 0 {
			s, ds := parse.ParseAtConts(loc.file, c.Args[i], loc.line, loc.char, loc.conts)
			if len(ds) == 0 {
				defer in.pushFrame("source", loc.file)()
				return in.evalScriptUnit(s)
			}
		}
	}
	s, err := in.scriptFor(c, i)
	if err != nil {
		return "", err
	}
	return in.runBodyScript(s, c.Word(i), c.inline)
}

// evalWordBody evaluates the text of a word seen in a parsed script, such as
// an arm of a switch, as a script.
func (in *Interp) evalWordBody(w *parse.Word, text string, inline bool) (string, error) {
	var s *parse.Script
	var err error
	if w != nil && w.Kind == parse.Braced {
		var ok bool
		if s, ok = in.scriptCache[w]; !ok {
			var ds []diag.Diagnostic
			s, ds = parse.ParseAtConts(in.file, text, w.InnerPos.Line, w.InnerPos.Character, w.Conts)
			if len(ds) > 0 {
				return "", in.syntaxError(ds[0])
			}
			in.scriptCache[w] = s
		}
	} else if s, err = in.parseText(text, in.file, 0, 0); err != nil {
		return "", err
	}
	return in.runBodyScript(s, w, inline)
}

func (in *Interp) runBodyScript(s *parse.Script, w *parse.Word, inline bool) (string, error) {
	lit := w != nil && w.Kind == parse.Braced
	if inline && w != nil {
		if _, ok := w.Literal(); ok {
			return in.evalScript(s)
		}
	}
	if inline && lit {
		return in.evalScript(s)
	}
	typ, file := "eval", ""
	if f, ok := in.topSource(); ok && lit {
		typ, file = "source", f
	}
	defer in.pushFrame(typ, file)()
	return in.evalScriptUnit(s)
}

// evalScriptUnit runs s as a unit of its own.
func (in *Interp) evalScriptUnit(s *parse.Script) (string, error) {
	su, sb := in.unit, in.unitBase
	in.nextUnit++
	in.unit, in.unitBase = in.nextUnit, s.BaseLine
	in.lastLine = 1
	defer func() { in.unit, in.unitBase = su, sb }()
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

// setInfo installs an explicit errorInfo, as "error" and "return -errorinfo"
// do: it is used as is, and the command that supplied it is not logged.
func (e *Exception) setInfo(info string) {
	e.ErrorInfo = info
	if info != "" {
		e.started, e.skipLog = true, true
	}
}

// addInfo appends a line to the error's errorInfo, starting it with the
// message first if nothing has been recorded yet.
func (e *Exception) addInfo(text string) {
	if !e.started {
		e.started = true
		if e.ErrorInfo == "" {
			e.ErrorInfo = e.Value
		}
	}
	e.ErrorInfo += text
}

// logCommand records the command an error passed through, once per unit: the
// first one as "while executing", the ones around it as "invoked from
// within". line is the command's line in the file, for the trace of a
// procedure or loop that contains it.
func (in *Interp) logCommand(err error, text string, line int) {
	e, ok := err.(*Exception)
	if !ok || e.Code != CodeError || e.loggedUnit == in.unit && in.unit != 0 {
		return
	}
	e.loggedUnit = in.unit
	in.logStack(e, text)
	if e.skipLog {
		// An explicit errorInfo keeps the line of the error it was copied from.
		e.Line = in.lastLine
	} else {
		e.Line = line - in.unitBase + 1
		in.lastLine = e.Line
	}
	in.appendCommand(e, text)
}

// logStack extends the error's stack (see "info errorstack"): the innermost
// command first, then one entry for the frame each logged command ran in.
func (in *Interp) logStack(e *Exception, text string) {
	if e.stackLogged {
		// A failing execution trace has already described this level.
		e.stackLogged = false
		return
	}
	if !e.stackStarted {
		e.stackStarted = true
		e.Stack = []string{"INNER", text}
	}
	ef := in.execFrame
	switch {
	case ef == nil || ef == in.global && in.cur == in.global:
	case ef.args == nil && !ef.fake:
	case in.cur != ef:
		e.Stack = append(e.Stack, "UP", strconv.Itoa(ef.level-in.cur.level))
	default:
		e.Stack = append(e.Stack, "CALL", JoinList(ef.args))
	}
	in.errorStack = e.Stack
}

func (in *Interp) appendCommand(e *Exception, text string) {
	if e.skipLog {
		e.skipLog = false
		return
	}
	const limit = 153
	if len(text) > limit {
		cut := limit - 3
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "..."
	}
	lead := "invoked from within"
	if !e.started {
		lead = "while executing"
	}
	e.addInfo("\n    " + lead + "\n\"" + text + "\"")
	// Code that traces ::errorInfo expects it written as the error unwinds.
	if v, ok := in.globalNS.vars["errorInfo"]; ok && v.hasTraces() && !v.isArray {
		v.val, v.defined = e.ErrorInfo, true
		_ = in.runTraces(v, "::errorInfo", "", false, "write", "can't set \"errorInfo\"")
	}
}

// context adds a context line to err unless the command is compiled inline,
// where Tcl records none.
func (c *Call) context(err error, format string, args ...any) error {
	if c.inline {
		return err
	}
	return addContext(err, format, args...)
}

// addContext appends a parenthesised context line, such as
// ("for" body line 2), to a running error.
func addContext(err error, format string, args ...any) error {
	if e, ok := err.(*Exception); ok && e.Code == CodeError {
		e.addInfo("\n    (" + fmt.Sprintf(strings.ReplaceAll(format, "%q", `"%s"`), args...) + ")")
	}
	return err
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
	in.noteCommand(cmd.Text, cmd.Pos.Line)
	in.cmdCount++
	in.okExtra = nil
	args := make([]string, 0, len(cmd.Words))
	expanded := false
	var words []*parse.Word
	for _, w := range cmd.Words {
		v, err := in.evalWord(w)
		if err != nil {
			in.logCommand(err, cmd.Text, cmd.Pos.Line)
			return "", in.annotate(err, cmd)
		}
		if w.Expand {
			expanded = true
			elems, lerr := SplitList(v)
			if lerr != nil {
				in.logCommand(lerr, cmd.Text, cmd.Pos.Line)
				return "", in.annotate(lerr, cmd)
			}
			var ew []*parse.Word
			simple := w.Kind == parse.Braced
			if w.Kind == parse.Quoted && !strings.Contains(w.Raw, "\\") {
				if l, ok := w.Literal(); ok && l == strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(w.Raw, "{*}"), "\""), "\"") {
					simple = true
				}
			}
			if simple {
				if ew = parse.ParseListAt(in.file, v, w.InnerPos.Line, w.InnerPos.Character, w.Conts); len(ew) != len(elems) {
					ew = nil
				}
			}
			if ew == nil {
				ew = make([]*parse.Word, len(elems))
			}
			args = append(args, elems...)
			words = append(words, ew...)
			continue
		}
		args = append(args, v)
		words = append(words, w)
	}
	if len(args) == 0 {
		return "", nil
	}
	call := &Call{Args: args, Cmd: cmd, Pos: cmd.Pos, expanded: expanded}
	if expanded {
		call.words = words
	}
	if w := cmd.Words[0]; w.Kind == parse.Bare && len(w.Parts) == 1 {
		if _, lit := w.Parts[0].(*parse.Literal); lit && inlineCmds[args[0]] {
			call.inline = true
		}
	}
	if f, ok := in.topSource(); ok && len(args) > 1 {
		// The literal arguments of a running command keep the places they
		// were written, wherever they are passed on to be evaluated.
		for k, w := range call.literalWords(cmd) {
			if w != nil && w.Kind == parse.Braced && k > 0 {
				text := args[k]
				old, had := in.litPos[text]
				in.litPos[text] = litLoc{f, w.InnerPos.Line, w.InnerPos.Character, w.Conts}
				defer func() {
					if had {
						in.litPos[text] = old
					} else {
						delete(in.litPos, text)
					}
				}()
			}
		}
	}
	r, err := in.invoke(call)
	if err != nil {
		in.logCommand(err, cmd.Text, cmd.Pos.Line)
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
	r, err := in.invoke(&Call{Args: args})
	if e, ok := err.(*Exception); ok && e.Code == CodeError {
		// A command run from Go is logged on its own, as Tcl_EvalObjv does;
		// the command around it records itself afterwards.
		in.appendCommand(e, JoinList(args))
		e.loggedUnit = 0
	}
	return r, err
}

func (in *Interp) invoke(c *Call) (string, error) {
	name := c.Args[0]
	cmd, _, ok := in.findCmd(name)
	if df := in.cur.def; df != nil && !strings.HasPrefix(name, "::") {
		// Definition commands come first, and may be abbreviated to a
		// unique prefix when nothing else has the name.
		if c2, ok2 := in.defCommand(df, name, false); ok2 {
			cmd, ok = c2, true
		} else if !ok {
			if c2, ok2 := in.defCommand(df, name, true); ok2 {
				cmd, ok = c2, true
			}
		}
	}
	if fc := in.forceCmd; fc != nil {
		in.forceCmd = nil
		cmd, ok = fc, true
	}
	if !ok && in.cur.ns.dead && !strings.HasPrefix(name, "::") {
		e := errorf("namespace %q not found", in.cur.ns.name)
		e.ErrorCode = "TCL LOOKUP NAMESPACE " + in.cur.ns.name
		return "", e
	}
	if !ok {
		h := in.cur.ns.unknown
		if h == nil {
			h = in.globalNS.unknown
		}
		if h == nil {
			h = []string{"::unknown"}
		}
		words := append(append([]string{}, h...), c.Args...)
		u, _, found := in.findCmd(words[0])
		if !found {
			e := errorf("invalid command name %q", name)
			e.ErrorCode = "TCL LOOKUP COMMAND " + QuoteElement(name, false)
			return "", e
		}
		c = &Call{Args: words, Cmd: c.Cmd, Pos: c.Pos, expanded: true}
		cmd = u
	}
	if in.Trace != nil {
		in.Trace(c)
	}
	var etr []*execTrace
	if cmd.origin != "" {
		etr = cmd.etraces
		if cmd = in.followImport(cmd); cmd == nil {
			e := errorf("invalid command name %q", name)
			e.ErrorCode = "TCL LOOKUP COMMAND " + QuoteElement(name, false)
			return "", e
		}
		if len(etr) > 0 {
			etr = append(append([]*execTrace(nil), etr...), cmd.etraces...)
		}
	}
	if etr == nil {
		etr = cmd.etraces
	}
	if !compiledCmd(c) {
		in.cmdCount++
	}
	if len(in.stepTraces) == 0 && len(etr) == 0 {
		return in.dispatch(cmd, c)
	}
	// A command watched by a step trace higher up runs the step traces.
	steps := in.stepTraces
	if len(steps) > 0 {
		for _, l := range steps {
			if err := in.runExecTraces(l, "enterstep", c.Args, 0, ""); err != nil {
				return "", err
			}
		}
	}
	if err := in.runExecTraces(etr, "enter", c.Args, 0, ""); err != nil {
		return "", err
	}
	if cmd.dead {
		// The trace deleted the command: run whatever the name means now.
		nc, _, ok := in.findCmd(name)
		if ok {
			nc = in.followImport(nc)
		}
		if !ok || nc == nil || nc.dead {
			e := errorf("invalid command name %q", name)
			e.ErrorCode = "TCL LOOKUP COMMAND " + QuoteElement(name, false)
			return "", e
		}
		return in.dispatch(nc, c)
	}
	var fresh []*execTrace
	for _, t := range etr {
		if !(t.has("enterstep") || t.has("leavestep")) {
			continue
		}
		dup := false
		for _, l := range steps {
			for _, x := range l {
				if x == t {
					dup = true
				}
			}
		}
		if !dup {
			fresh = append(fresh, t)
		}
	}
	if len(fresh) > 0 {
		in.stepTraces = append(append([][]*execTrace(nil), in.stepTraces...), fresh)
	}
	r, err := in.dispatch(cmd, c)
	in.stepTraces = steps
	code, res, _ := exceptionInfo(r, err)
	leave := etr
	for _, t := range cmd.etraces {
		known := false
		for _, x := range etr {
			known = known || x == t
		}
		if !known && !t.gone {
			leave = append(append([]*execTrace(nil), leave...), t)
		}
	}
	if terr := in.runExecTraces(leave, "leave", c.Args, code, res); terr != nil {
		return "", terr
	}
	for _, l := range steps {
		if terr := in.runExecTraces(l, "leavestep", c.Args, code, res); terr != nil {
			return "", terr
		}
	}
	return r, err
}

func (in *Interp) dispatch(cmd *command, c *Call) (string, error) {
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

// inlineCmds are the commands that run a script and that Tcl compiles into
// the bytecode of the script containing them when written literally. The
// scripts they run share their caller's unit, so an error there is recorded
// once, at the command that failed.
var inlineCmds = map[string]bool{
	"if": true, "for": true, "while": true, "foreach": true, "lmap": true,
	"catch": true, "try": true,
}

// compiledNames are the commands Tcl compiles to bytecode, which therefore
// count once towards "info cmdcount" where other commands count twice.
var compiledNames = map[string]bool{
	"append": true, "break": true, "catch": true, "concat": true, "continue": true, "dict": true, "expr": true,
	"for": true, "foreach": true, "global": true, "if": true, "incr": true, "lappend": true, "lassign": true,
	"lindex": true, "linsert": true, "list": true, "llength": true, "lmap": true, "lrange": true,
	"lrepeat": true, "lreplace": true, "lset": true, "regexp": true, "regsub": true, "return": true,
	"set": true, "string": true, "switch": true, "throw": true, "try": true, "unset": true, "upvar": true,
	"variable": true, "while": true, "yield": true,
}

func compiledCmd(c *Call) bool {
	name := strings.TrimPrefix(c.Args[0], "::")
	if compiledNames[name] {
		return true
	}
	if len(c.Args) < 2 {
		return false
	}
	switch name {
	case "info":
		return c.Args[1] == "exists" || c.Args[1] == "level" || c.Args[1] == "object"
	case "array":
		return c.Args[1] == "exists" || c.Args[1] == "get" || c.Args[1] == "set" || c.Args[1] == "unset"
	case "namespace":
		switch c.Args[1] {
		case "code", "current", "qualifiers", "tail", "upvar", "which":
			return true
		}
	}
	return false
}

// litLoc is where a script written literally in a file sits.
type litLoc struct {
	file       string
	line, char int
	conts      []int
}

// literalWords gives the parsed word behind each argument.
func (c *Call) literalWords(cmd *parse.Command) []*parse.Word {
	if c.words != nil {
		return c.words
	}
	if len(cmd.Words) == len(c.Args) {
		return cmd.Words
	}
	return nil
}
