package tickle

import (
	"strconv"
	"strings"
)

// cmdTrace is a command or execution trace: the operations watched, the
// command prefix to run, and whether it is running now (a trace does not
// fire for what its own handler does).
type execTrace struct {
	ops    string
	cmd    string
	active bool
	gone   bool // removed, so it no longer fires
}

func (t *execTrace) has(op string) bool {
	for _, o := range strings.Fields(t.ops) {
		if o == op {
			return true
		}
	}
	return false
}

func (in *Interp) traceTarget(name string) (*command, string, error) {
	cmd, key, ok := in.findCmd(name)
	if !ok {
		return nil, "", errorf("unknown command %q", name)
	}
	return cmd, key, nil
}

func (in *Interp) traceCmdChange(add bool, kind, name string, ops []string, cmd string) error {
	c, _, err := in.traceTarget(name)
	if err != nil {
		return err
	}
	list := &c.ctraces
	order := []string{"delete", "rename"}
	if kind == "execution" {
		list, order = &c.etraces, []string{"enter", "leave", "enterstep", "leavestep"}
	}
	opstr := canonOps(ops, order)
	if add {
		*list = append([]*execTrace{{ops: opstr, cmd: cmd}}, *list...)
		return nil
	}
	for i, t := range *list {
		if t.cmd == cmd && t.ops == opstr {
			t.gone = true
			*list = append((*list)[:i:i], (*list)[i+1:]...)
			break
		}
	}
	return nil
}

func (in *Interp) traceCmdInfo(kind, name string) (string, error) {
	c, _, err := in.traceTarget(name)
	if err != nil {
		return "", err
	}
	list := c.ctraces
	if kind == "execution" {
		list = c.etraces
	}
	var out []string
	for _, t := range list {
		out = append(out, JoinList([]string{JoinList(strings.Fields(t.ops)), t.cmd}))
	}
	return JoinList(out), nil
}

// fireCommandTraces runs the rename or delete traces of cmd. newName is
// empty for a deletion. Errors are ignored, as Tcl does.
func (in *Interp) fireCommandTraces(cmd *command, old, newName, op string) {
	for _, t := range append([]*execTrace(nil), cmd.ctraces...) {
		if !t.has(op) || t.active || t.gone {
			continue
		}
		t.active = true
		q := func(n string) string {
			if n != "" && !strings.HasPrefix(n, "::") {
				return "::" + n
			}
			return n
		}
		_, _ = in.Eval(t.cmd + " " + JoinList([]string{q(old), q(newName), op}))
		t.active = false
	}
}

func traceText(s string) string {
	if len(s) > 55 {
		s = s[:55] + "..."
	}
	return s
}

// runExecTraces runs the execution traces of op ("enter", "leave" and the
// step forms) for the command line words. For leave the code and result are
// passed too. An error from a trace is returned.
func (in *Interp) runExecTraces(list []*execTrace, op string, words []string, code Code, result string) error {
	ordered := append([]*execTrace(nil), list...)
	if strings.HasPrefix(op, "leave") {
		// Leave traces run in the order they were added.
		for i, j := 0, len(ordered)-1; i < j; i, j = i+1, j-1 {
			ordered[i], ordered[j] = ordered[j], ordered[i]
		}
	}
	for _, t := range ordered {
		if !t.has(op) || t.active || t.gone {
			continue
		}
		args := []string{JoinList(words)}
		if strings.HasPrefix(op, "leave") {
			args = append(args, strconv.Itoa(int(code)), result)
		}
		args = append(args, op)
		t.active = true
		savedSteps := in.stepTraces
		in.stepTraces = nil
		savedExtra := in.okExtra
		_, err := in.nonNRE(func() (string, error) { return in.Eval(t.cmd + " " + JoinList(args)) })
		in.okExtra = savedExtra
		in.stepTraces = savedSteps
		t.active = false
		if err != nil {
			if e, ok := err.(*Exception); ok && e.Code == CodeError {
				addContext(e, "%s trace on \"%s\"", strings.TrimSuffix(strings.TrimSuffix(op, "step"), ""), traceText(JoinList(words)))
				e.stackLogged = true
			}
			return err
		}
	}
	return nil
}
