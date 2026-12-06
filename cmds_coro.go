package tickle

// Coroutines run on their own goroutine, but only one goroutine runs at a
// time: control passes over channels, and the interpreter's stack-like state
// is swapped as it does.

type coMsg struct {
	val   string
	err   error
	to    []string // yieldto: the command the resumer should run
	fin   bool     // the coroutine body has finished
	kill  bool     // unwind and exit
	args  []string
	toNS  *namespace
	probe []string // coroprobe: run this in the coroutine, then stay suspended
}

type coroState struct {
	cur                *frame
	depth              int
	cframes            []*cmdFrame
	execFrame          *frame
	execProc           *procDef
	execLambda         string
	call               *Call
	stepTraces         [][]*execTrace
	errorStack         []string
	curCoro            *coro
	unit, nextUnit, ub int
	lastLine           int
}

type coro struct {
	name    string
	key     string
	resume  chan coMsg
	yield   chan coMsg
	saved   coroState
	started bool
	running bool
	done    bool
	toMode  bool // suspended in yieldto
	injects [][]string
	baseLen int // frames below the coroutine's own, while it runs
	cstack  int // callbacks from commands that cannot be suspended
}

type coKill struct{}

func (in *Interp) saveCoro() coroState {
	return coroState{in.cur, in.depth, in.cframes, in.execFrame, in.execProc, in.execLambda, in.call,
		in.stepTraces, in.errorStack, in.curCoro, in.unit, in.nextUnit, in.unitBase, in.lastLine}
}

func (in *Interp) restoreCoro(s coroState) {
	in.cur, in.depth, in.cframes, in.execFrame, in.execProc, in.execLambda, in.call = s.cur, s.depth, s.cframes, s.execFrame, s.execProc, s.execLambda, s.call
	in.stepTraces, in.errorStack, in.curCoro = s.stepTraces, s.errorStack, s.curCoro
	in.unit, in.nextUnit, in.unitBase, in.lastLine = s.unit, s.nextUnit, s.ub, s.lastLine
}

// enter passes control to the coroutine and waits for it to yield or finish.
func (in *Interp) enterCoro(co *coro, msg coMsg) coMsg {
	outer := in.saveCoro()
	in.restoreCoro(co.saved)
	// The coroutine's own frames sit on top of the resumer's.
	base := len(outer.cframes)
	in.cframes = append(append([]*cmdFrame(nil), outer.cframes...), co.saved.cframes...)
	in.curCoro = co
	co.baseLen = base
	co.running = true
	co.resume <- msg
	reply := <-co.yield
	co.running = false
	co.saved = in.saveCoro()
	if len(in.cframes) >= base {
		co.saved.cframes = append([]*cmdFrame(nil), in.cframes[base:]...)
	}
	in.restoreCoro(outer)
	if reply.fin {
		co.done = true
	}
	return reply
}

func cmdCoroutine(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 3 {
		return "", wrongArgs("coroutine name cmd ?arg ...?")
	}
	key, ns := in.defineKey(c.Args[1])
	co := &coro{name: c.Args[1], key: key, resume: make(chan coMsg), yield: make(chan coMsg)}
	base := in.global
	if ns != in.globalNS {
		base = &frame{vars: ns.vars, ns: ns, nsFrame: true, caller: in.global}
	}
	co.saved = coroState{cur: base, execFrame: base, curCoro: co}
	words := append([]string(nil), c.Args[2:]...)
	command := &command{name: key, coro: co}
	command.fn = func(in *Interp, c *Call) (string, error) { return co.resumeCmd(in, c) }
	command.onDelete = func() { in.killCoro(co) }
	in.cmds[key] = command
	go func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(coKill); ok {
					co.yield <- coMsg{fin: true}
					return
				}
				co.yield <- coMsg{fin: true, err: errorf("internal error in coroutine: %v", r)}
			}
		}()
		<-co.resume
		res, err := in.evalBare(JoinList(words))
		co.yield <- coMsg{val: res, err: err, fin: true}
	}()
	co.started = true
	return in.finishResume(co, in.enterCoro(co, coMsg{}))
}

// finishResume handles what the coroutine sent back to its resumer.
func (in *Interp) finishResume(co *coro, r coMsg) (string, error) {
	if r.fin {
		if cur, ok := in.cmds[co.key]; ok && cur.coro == co {
			delete(in.cmds, co.key)
			in.fireCommandTraces(cur, co.key, "", "delete")
		}
		return r.val, r.err
	}
	if r.to != nil {
		if r.toNS != nil && r.toNS.dead {
			co.toMode = true
			e := errorf("yieldto called in deleted namespace")
			e.ErrorCode = "TCL COROUTINE YIELDTO_NO_NS"
			return "", e
		}
		co.toMode = true
		return in.Eval(JoinList(r.to))
	}
	co.toMode = false
	return r.val, nil
}

func (co *coro) resumeCmd(in *Interp, c *Call) (string, error) {
	if co.done {
		return "", errorf("invalid command name %q", c.Args[0])
	}
	if co.running {
		e := errorf("coroutine %q is already running", c.Args[0])
		e.ErrorCode = "TCL COROUTINE BUSY"
		return "", e
	}
	msg := coMsg{}
	if co.toMode {
		msg.val = JoinList(c.Args[1:])
	} else {
		if len(c.Args) > 2 {
			return "", wrongArgs(c.Args[0] + " ?arg?")
		}
		if len(c.Args) == 2 {
			msg.val = c.Args[1]
		}
	}
	return in.finishResume(co, in.enterCoro(co, msg))
}

// killCoro unwinds a suspended coroutine when its command is deleted.
func (in *Interp) killCoro(co *coro) {
	if co.done || co.running || !co.started {
		return
	}
	in.enterCoro(co, coMsg{kill: true})
}

func cmdYield(in *Interp, c *Call) (string, error) {
	if len(c.Args) > 2 {
		return "", wrongArgs("yield ?returnValue?")
	}
	co := in.curCoro
	if co == nil {
		e := errorf("yield can only be called in a coroutine")
		e.ErrorCode = "TCL COROUTINE ILLEGAL_YIELD"
		return "", e
	}
	if co.cstack > 0 {
		e := errorf("cannot yield: C stack busy")
		e.ErrorCode = "TCL COROUTINE CANT_YIELD"
		return "", e
	}
	val := ""
	if len(c.Args) == 2 {
		val = c.Args[1]
	}
	return in.suspend(co, coMsg{val: val})
}

func cmdYieldto(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("yieldto command ?arg ...?")
	}
	co := in.curCoro
	if co == nil {
		e := errorf("yieldto can only be called in a coroutine")
		e.ErrorCode = "TCL COROUTINE ILLEGAL_YIELD"
		return "", e
	}
	if co.cstack > 0 {
		e := errorf("cannot yield: C stack busy")
		e.ErrorCode = "TCL COROUTINE CANT_YIELD"
		return "", e
	}
	// Resolve the command now, in the namespace of the coroutine.
	words := append([]string(nil), c.Args[1:]...)
	if _, key, ok := in.findCmd(words[0]); ok {
		words[0] = "::" + key
	}
	return in.suspend(co, coMsg{to: words, toNS: in.cur.ns})
}

func (in *Interp) suspend(co *coro, m coMsg) (string, error) {
	op := "yield"
	if m.to != nil {
		op = "yieldto"
	}
	co.yield <- m
	var r coMsg
	for {
		r = <-co.resume
		if r.kill {
			panic(coKill{})
		}
		if r.probe == nil {
			break
		}
		res, err := in.evalBare(JoinList(r.probe))
		co.yield <- coMsg{val: res, err: err}
	}
	val := r.val
	// Injected commands run in the coroutine in place of the resumption, the
	// most recent first, each passing its result on.
	for len(co.injects) > 0 {
		inj := co.injects[len(co.injects)-1]
		co.injects = co.injects[:len(co.injects)-1]
		res, err := in.evalBare(JoinList(append(append([]string(nil), inj...), op, val)))
		if err != nil {
			return "", err
		}
		val = res
	}
	return val, r.err
}

func (in *Interp) coroArg(c *Call, what string) (*coro, error) {
	if len(c.Args) < 3 {
		return nil, wrongArgs(c.Args[0] + " coroName cmd ?arg1 arg2 ...?")
	}
	cmd, _, ok := in.findCmd(c.Args[1])
	if !ok || cmd.coro == nil || cmd.coro.done {
		return nil, errorf("can only inject a %scommand into a coroutine", what)
	}
	return cmd.coro, nil
}

func cmdCoroinject(in *Interp, c *Call) (string, error) {
	co, err := in.coroArg(c, "")
	if err != nil {
		return "", err
	}
	co.injects = append(co.injects, append([]string(nil), c.Args[2:]...))
	return "", nil
}

func cmdCoroprobe(in *Interp, c *Call) (string, error) {
	co, err := in.coroArg(c, "probe ")
	if err != nil {
		return "", err
	}
	if co.running {
		return "", errorf("can only inject a probe command into a suspended coroutine")
	}
	r := in.enterCoro(co, coMsg{probe: append([]string(nil), c.Args[2:]...)})
	return r.val, r.err
}

func cmdCorotype(in *Interp, c *Call) (string, error) {
	if len(c.Args) != 2 {
		return "", wrongArgs("corotype coroName")
	}
	cmd, _, ok := in.findCmd(c.Args[1])
	if !ok || cmd.coro == nil {
		return "", errorf("can only get coroutine type of a coroutine")
	}
	switch {
	case cmd.coro.running:
		return "active", nil
	case cmd.coro.toMode:
		return "yieldto", nil
	}
	return "yield", nil
}

// tailcallInfo is a command a procedure frame runs, in its caller's place,
// once the frame has returned.
type tailcallInfo struct {
	words []string
	cmd   *command
}

func cmdTailcall(in *Interp, c *Call) (string, error) {
	if len(c.Args) == 1 {
		if in.cur.tail != nil {
			in.cur.tail = nil
			return "", nil
		}
		return "", wrongArgs("tailcall command ?arg ...?")
	}
	if in.cur == in.global || in.cur.nsFrame {
		e := errorf("tailcall can only be called from a proc, lambda or method")
		e.ErrorCode = "TCL TAILCALL ILLEGAL"
		return "", e
	}
	tc := &tailcallInfo{words: append([]string(nil), c.Args[1:]...)}
	if cmd, _, ok := in.findCmd(tc.words[0]); ok {
		tc.cmd = cmd
	}
	in.cur.tail = tc
	return "", &Exception{Code: CodeReturn, ReturnCode: CodeOK, Level: 1}
}

func registerCoro(in *Interp) {
	in.Register("coroutine", cmdCoroutine)
	in.Register("yield", cmdYield)
	in.Register("yieldto", cmdYieldto)
	in.Register("tailcall", cmdTailcall)
	in.Register("coroinject", cmdCoroinject)
	in.Register("coroprobe", cmdCoroprobe)
	in.Register("tcl::unsupported::coroinject", cmdCoroinject)
	in.Register("tcl::unsupported::coroprobe", cmdCoroprobe)
	in.Register("tcl::unsupported::corotype", cmdCorotype)
}

// nonNRE runs f the way Tcl runs a callback from a command that is not
// non-recursive: a coroutine cannot yield inside it.
func (in *Interp) nonNRE(f func() (string, error)) (string, error) {
	if co := in.curCoro; co != nil {
		co.cstack++
		defer func() { co.cstack-- }()
	}
	return f()
}
