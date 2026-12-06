package tickle

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

// The event loop is virtual: waiting for a timer advances a clock skew
// instead of sleeping, so scripts that use after and vwait run at once.

type timerEvent struct {
	id     string
	due    int64 // milliseconds on the interpreter clock
	script string
	seq    int
	idle   bool
}

type eventState struct {
	events []*timerEvent
	next   int
	skew   int64 // milliseconds the clock has been moved on by waiting
	boot   time.Time
	// bgHandler is the command background errors go to; bgq holds the
	// ones not yet reported.
	bgHandler string
	bgq       []bgError
	bgBusy    bool
}

type bgError struct {
	msg  string
	opts []string
}

func (in *Interp) evs() *eventState {
	if in.ev == nil {
		in.ev = &eventState{boot: time.Now()}
	}
	return in.ev
}

// nowMS is the interpreter clock in milliseconds since it started.
func (in *Interp) nowMS() int64 {
	e := in.evs()
	return time.Since(e.boot).Milliseconds() + e.skew
}

// runDue runs the idle and timer events that are due and reports whether any
// ran. Errors in event scripts are dropped, as when no bgerror is set.
func (in *Interp) runDue(idleOnly bool) bool {
	e := in.evs()
	ran := false
	for {
		var pick *timerEvent
		now := in.nowMS()
		in.flushBG()
		for _, ev := range e.events {
			if ev.idle || (!idleOnly && ev.due <= now) {
				if pick == nil || (!ev.idle && pick.idle) || (ev.idle == pick.idle && (ev.due < pick.due || ev.due == pick.due && ev.seq < pick.seq)) {
					pick = ev
				}
			}
		}
		if pick == nil {
			return ran
		}
		if idleOnly && !pick.idle {
			return ran
		}
		in.dropEvent(pick)
		ran = true
		in.runEvent(pick)
	}
}

func (in *Interp) dropEvent(ev *timerEvent) {
	e := in.evs()
	for i, x := range e.events {
		if x == ev {
			e.events = append(e.events[:i:i], e.events[i+1:]...)
			return
		}
	}
}

func (in *Interp) runEvent(ev *timerEvent) {
	saved := in.cur
	in.cur = in.global
	defer func() { in.cur = saved }()
	if _, err := in.nonNRE(func() (string, error) { return in.Eval(ev.script) }); err != nil {
		in.reportBG(err)
	}
}

// reportBG queues a background error for the handler.
func (in *Interp) reportBG(err error) {
	if err == nil {
		return
	}
	e, ok := err.(*Exception)
	if !ok || e.Code != CodeError {
		return
	}
	_, _, opts := exceptionInfo("", err)
	in.evs().bgq = append(in.evs().bgq, bgError{e.Value, opts})
}

// flushBG hands queued background errors to the handler.
func (in *Interp) flushBG() {
	e := in.evs()
	if e.bgBusy {
		return
	}
	e.bgBusy = true
	defer func() { e.bgBusy = false }()
	for len(e.bgq) > 0 {
		b := e.bgq[0]
		e.bgq = e.bgq[1:]
		h := e.bgHandler
		if h == "" {
			if _, _, ok := in.findCmd("bgerror"); !ok {
				continue
			}
			h = "bgerror"
		}
		saved := in.cur
		in.cur = in.global
		_, _ = in.nonNRE(func() (string, error) { return in.Eval(h + " " + JoinList([]string{b.msg, JoinList(b.opts)})) })
		in.cur = saved
	}
}

// sleepUntil moves the clock on to the earliest timer and reports false when
// there is nothing to wait for.
func (in *Interp) sleepToNext() bool {
	e := in.evs()
	var first *timerEvent
	for _, ev := range e.events {
		if !ev.idle && (first == nil || ev.due < first.due) {
			first = ev
		}
	}
	if first == nil {
		return false
	}
	if d := first.due - in.nowMS(); d > 0 {
		e.skew += d
	}
	return true
}

func badAfter(arg string) error {
	e := errorf("bad argument %q: must be cancel, idle, info, or an integer", arg)
	e.ErrorCode = "TCL LOOKUP INDEX argument"
	return e
}

func cmdAfter(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("after option ?arg ...?")
	}
	e := in.evs()
	a := c.Args[2:]
	sub := c.Args[1]
	if n, ok := parseNumber(sub); ok && n.isInt() {
		ms := n.big().Int64()
		if ms < 0 {
			ms = 0
		}
		if len(a) == 0 {
			// A plain sleep blocks without running events.
			e.skew += ms
			return "", nil
		}
		e.next++
		ev := &timerEvent{id: "after#" + strconv.Itoa(e.next-1), due: in.nowMS() + ms, script: concatArgs(a), seq: e.next}
		e.events = append(e.events, ev)
		return ev.id, nil
	}
	opts := []string{"cancel", "idle", "info"}
	sw, err := matchWord(sub, opts, "argument", false)
	if err != nil || sw == "" {
		return "", badAfter(sub)
	}
	switch sw {
	case "idle":
		if len(a) == 0 {
			return "", wrongArgs("after idle script ?script ...?")
		}
		e.next++
		ev := &timerEvent{id: "after#" + strconv.Itoa(e.next-1), idle: true, script: concatArgs(a), seq: e.next}
		e.events = append(e.events, ev)
		return ev.id, nil
	case "cancel":
		if len(a) == 0 {
			return "", wrongArgs("after cancel id|command")
		}
		script := concatArgs(a)
		for _, ev := range e.events {
			if ev.id == script || ev.script == script {
				in.dropEvent(ev)
				break
			}
		}
		return "", nil
	}
	// info
	if len(a) > 1 {
		return "", wrongArgs("after info ?id?")
	}
	if len(a) == 0 {
		var ids []string
		for _, ev := range e.events {
			ids = append(ids, ev.id)
		}
		sort.Slice(ids, func(i, j int) bool { return eventNum(ids[i]) > eventNum(ids[j]) })
		return JoinList(ids), nil
	}
	for _, ev := range e.events {
		if ev.id == a[0] {
			kind := "timer"
			if ev.idle {
				kind = "idle"
			}
			return JoinList([]string{ev.script, kind}), nil
		}
	}
	er := errorf("event %q doesn't exist", a[0])
	er.ErrorCode = "TCL LOOKUP EVENT " + a[0]
	return "", er
}

func eventNum(id string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(id, "after#"))
	return n
}

func cmdVwait(in *Interp, c *Call) (string, error) {
	a := c.Args[1:]
	timeout := int64(-1)
	nowait := false
	var names []string
	for i := 0; i < len(a); i++ {
		switch a[i] {
		case "-timeout":
			if i+1 >= len(a) {
				return "", wrongArgs("vwait ?-timeout ms? ?-nowait? ?-variable? ?-extended? ?--? ?varName ...?")
			}
			n, err := wideArg(a[i+1])
			if err != nil {
				return "", err
			}
			timeout = n
			i++
		case "-nowait":
			nowait = true
		case "-variable", "-extended":
		case "--":
			names = append(names, a[i+1:]...)
			i = len(a)
		default:
			names = append(names, a[i])
		}
	}
	if len(names) == 0 && timeout < 0 && !nowait {
		return "", wrongArgs("vwait ?-timeout ms? ?-nowait? ?-variable? ?-extended? ?--? ?varName ...?")
	}
	fired := false
	type hooked struct {
		v *variable
		t *varTrace
	}
	var hooks []hooked
	for _, n := range names {
		v, _, _, _, err := in.traceVar(n, true)
		if err != nil {
			return "", err
		}
		if v == nil {
			continue
		}
		tr := &varTrace{ops: "write unset", fn: func() { fired = true }}
		v.traces = append([]*varTrace{tr}, v.traces...)
		hooks = append(hooks, hooked{v, tr})
	}
	defer func() {
		for _, h := range hooks {
			for i, t := range h.v.traces {
				if t == h.t {
					h.v.traces = append(h.v.traces[:i:i], h.v.traces[i+1:]...)
					break
				}
			}
		}
	}()
	if nowait {
		return "", nil
	}
	e := in.evs()
	var deadline int64
	if timeout >= 0 {
		deadline = in.nowMS() + timeout
	}
	for !fired {
		in.runDue(false)
		if fired {
			break
		}
		if timeout >= 0 && in.nowMS() >= deadline {
			return "0", nil
		}
		if in.hasIdle() {
			in.runDue(true)
			continue
		}
		if !in.sleepToNext() {
			if timeout >= 0 {
				e.skew += deadline - in.nowMS()
				return "0", nil
			}
			name := ""
			if len(names) > 0 {
				name = names[0]
			}
			er := errorf("can't wait for variable %q: would wait forever", name)
			er.ErrorCode = "TCL EVENT NO_SOURCES"
			return "", er
		}
		if timeout >= 0 && in.nowMS() > deadline {
			e.skew -= in.nowMS() - deadline
		}
	}
	if timeout >= 0 {
		return "1", nil
	}
	return "", nil
}

func (in *Interp) hasIdle() bool {
	for _, ev := range in.evs().events {
		if ev.idle {
			return true
		}
	}
	return false
}

func cmdUpdate(in *Interp, c *Call) (string, error) {
	if len(c.Args) > 2 {
		return "", wrongArgs("update ?idletasks?")
	}
	if len(c.Args) == 2 {
		if c.Args[1] != "idletasks" {
			e := errorf("bad option %q: must be idletasks", c.Args[1])
			e.ErrorCode = "TCL LOOKUP INDEX option " + c.Args[1]
			return "", e
		}
		in.runDue(true)
		in.flushBG()
		return "", nil
	}
	in.runDue(false)
	in.runDue(true)
	in.flushBG()
	return "", nil
}

func registerEvents(in *Interp) {
	in.Register("after", cmdAfter)
	in.Register("vwait", cmdVwait)
	in.Register("update", cmdUpdate)
}
