package tickle

import (
	"strconv"
)

// cmdFrame is one entry of the stack "info frame" reports: a script being
// run and the command it is on.
type cmdFrame struct {
	// typ is "source" for a script with a known file position, "eval" for
	// one built at run time and "proc" for a procedure body built at run time.
	typ  string
	file string
	cmd  string
	line int
	// exec is the call frame that was running when the script started, and
	// proc and lambda say what it was a call of.
	exec   *frame
	proc   *procDef
	lambda string
}

// pushFrame starts a script frame and returns what ends it.
func (in *Interp) pushFrame(typ, file string) func() {
	fr := &cmdFrame{typ: typ, file: file, exec: in.execFrame, proc: in.execProc, lambda: in.execLambda}
	in.cframes = append(in.cframes, fr)
	n := len(in.cframes)
	return func() { in.cframes = in.cframes[:n-1] }
}

// topSource reports whether the script now running has a known location, so
// scripts written literally inside it do too.
func (in *Interp) topSource() (string, bool) {
	if n := len(in.cframes); n > 0 && in.cframes[n-1].typ == "source" {
		return in.cframes[n-1].file, true
	}
	return "", false
}

// noteCommand records the command about to run in the innermost frame.
func (in *Interp) noteCommand(text string, line int) {
	n := len(in.cframes)
	if n == 0 {
		return
	}
	if co := in.curCoro; co != nil && n == co.baseLen {
		// A coroutine's own script has no frame: the frame reported is its
		// resumer's.
		return
	}
	fr := in.cframes[n-1]
	fr.cmd = text
	if fr.typ == "source" {
		fr.line = line + 1
	} else {
		fr.line = line - in.unitBase + 1
	}
}

// infoFrame implements info frame.
func (in *Interp) infoFrame(a []string) (string, error) {
	if len(a) > 1 {
		return "", wrongArgs("info frame ?number?")
	}
	top := len(in.cframes)
	virtual := top == 0
	if virtual {
		top = 1
	}
	if len(a) == 0 {
		return strconv.Itoa(top), nil
	}
	level, err := wideArg(a[0])
	if err != nil {
		return "", err
	}
	bad := func() error {
		e := errorf("bad level %q", a[0])
		e.ErrorCode = "TCL LOOKUP LEVEL " + QuoteElement(a[0], false)
		return e
	}
	if level > int64(top) || level <= -int64(top) {
		return "", bad()
	}
	idx := int(level)
	if idx > 0 {
		idx--
	} else {
		idx = top - 1 + idx
	}
	if idx < 0 || idx >= top {
		return "", bad()
	}
	if virtual {
		return "type precompiled", nil
	}
	fr := in.cframes[idx]
	out := []string{"type", fr.typ, "line", strconv.Itoa(fr.line)}
	if fr.typ == "source" {
		out = append(out, "file", fr.file)
	}
	out = append(out, "cmd", fr.cmd)
	if cc := ooFrameCall(fr); cc != nil {
		m := cc.chain[cc.idx]
		out = append(out, "method", cc.name)
		if m.owner != nil {
			out = append(out, "class", m.owner.obj.name)
		} else {
			out = append(out, "object", cc.obj.name)
		}
	} else if fr.proc != nil {
		if fr.lambda != "" {
			out = append(out, "lambda", fr.lambda)
		} else if _, ok := in.cmds[fr.proc.name]; ok {
			out = append(out, "proc", "::"+fr.proc.name)
		}
	}
	if fr.exec != nil {
		for f := in.cur; f != nil; f = f.caller {
			if f == fr.exec {
				out = append(out, "level", strconv.Itoa(in.cur.level-fr.exec.level))
				break
			}
		}
	}
	return JoinList(out), nil
}

// EvalArgAs evaluates argument i of c as a script the way a test harness
// does: its source position is kept, and it runs as if from the procedure
// named procName, which must exist, while using the caller's variables.
func (in *Interp) EvalArgAs(c *Call, i int, procName string) (string, error) {
	cmd, _, ok := in.findCmd(procName)
	if !ok || cmd.proc == nil {
		return in.evalBody(c, i)
	}
	sf, sp, sl := in.execFrame, in.execProc, in.execLambda
	in.execFrame = &frame{level: in.cur.level + 1, caller: in.cur, fake: true}
	in.execProc, in.execLambda = cmd.proc, ""
	defer func() { in.execFrame, in.execProc, in.execLambda = sf, sp, sl }()
	return in.evalBody(c, i)
}

// EvalTextAs is EvalArgAs for script text that is not an argument of c.
func (in *Interp) EvalTextAs(text, procName string) (string, error) {
	cmd, _, ok := in.findCmd(procName)
	if !ok || cmd.proc == nil {
		return in.Eval(text)
	}
	sf, sp, sl := in.execFrame, in.execProc, in.execLambda
	in.execFrame = &frame{level: in.cur.level + 1, caller: in.cur, fake: true}
	in.execProc, in.execLambda = cmd.proc, ""
	defer func() { in.execFrame, in.execProc, in.execLambda = sf, sp, sl }()
	return in.Eval(text)
}

// ooFrameCall is the method call a procedure frame runs, if it is a method.
func ooFrameCall(fr *cmdFrame) *ooCall {
	if fr.exec == nil || fr.exec.oo == nil || fr.proc == nil {
		return nil
	}
	cc := fr.exec.oo
	if cc.idx < len(cc.chain) && cc.chain[cc.idx].proc == fr.proc {
		return cc
	}
	return nil
}
