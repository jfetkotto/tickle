package tickle

// The slot protocol (TIP 516): oo::define and oo::objdefine implement their
// filter, mixin, superclass and variable commands as instances of oo::Slot.

const ooSlotScript = `
oo::class create ::oo::Slot
oo::define ::oo::Slot {
    method Get {} {error unimplemented}
    method Set list {error unimplemented}
    method Resolve list {return $list}
    method -set args {
        set my [namespace which my]
        set args [lmap a $args {uplevel 1 [list $my Resolve $a]}]
        tailcall my Set $args
    }
    method -append args {
        set my [namespace which my]
        set args [lmap a $args {uplevel 1 [list $my Resolve $a]}]
        set current [uplevel 1 [list $my Get]]
        tailcall my Set [list {*}$current {*}$args]
    }
    method -appendifnew args {
        set my [namespace which my]
        set current [uplevel 1 [list $my Get]]
        foreach a $args {
            set a [uplevel 1 [list $my Resolve $a]]
            if {$a ni $current} {
                lappend current $a
            }
        }
        tailcall my Set $current
    }
    method -clear {} {tailcall my Set {}}
    method -prepend args {
        set my [namespace which my]
        set args [lmap a $args {uplevel 1 [list $my Resolve $a]}]
        set current [uplevel 1 [list $my Get]]
        tailcall my Set [list {*}$args {*}$current]
    }
    method -remove args {
        set my [namespace which my]
        set args [lmap a $args {uplevel 1 [list $my Resolve $a]}]
        set current [uplevel 1 [list $my Get]]
        tailcall my Set [lmap val $current {
            if {$val in $args} continue
            set val
        }]
    }
    forward --default-operation my -append
    method unknown args {
        set def --default-operation
        if {[llength $args] == 0} {
            tailcall my $def
        } elseif {![string match -* [lindex $args 0]]} {
            tailcall my $def {*}$args
        }
        next {*}$args
    }
    export -set -append -appendifnew -clear -prepend -remove
    unexport unknown destroy --default-operation
}
`

// ooLibScript defines the classes TclOO ships in its script library: the
// singleton and abstract metaclasses and the configure support classes. The
// property commands of oo::configurable are not provided.
const ooLibScript = `
namespace eval ::oo {
    ::oo::class create SingletonInstance {
        method destroy {} {
            ::return -code error -errorcode {TCL OO SINGLETON} "may not destroy a singleton object"
        }
        method <cloned> {originObject} {
            ::return -code error -errorcode {TCL OO SINGLETON} "may not clone a singleton object"
        }
    }
    ::oo::class create singleton {
        superclass ::oo::class
        variable object
        unexport create createWithNamespace
        method new args {
            if {![info exists object] || ![info object isa object $object]} {
                set object [next {*}$args]
                ::oo::objdefine $object mixin ::oo::SingletonInstance
            }
            return $object
        }
    }
    ::oo::class create abstract {
        superclass ::oo::class
        unexport create createWithNamespace new
    }
    ::oo::class create configuresupport::configurable
    ::oo::class create configurable {
        superclass ::oo::class
    }
    ::oo::Slot create configuresupport::readableproperties
    ::oo::Slot create configuresupport::writableproperties
    ::oo::Slot create configuresupport::objreadableproperties
    ::oo::Slot create configuresupport::objwritableproperties
}
`

type ooSlotImpl struct {
	name     string
	get      func(in *Interp, d *ooDef) []string
	set      func(in *Interp, d *ooDef, list []string) error
	class    bool // only for classes
	resolver bool // names classes
}

func (in *Interp) registerOOSlots() {
	if _, err := in.Eval(ooSlotScript); err != nil {
		panic("oo::Slot bootstrap: " + err.Error())
	}
	cls, err := in.ooFindClass("::oo::Slot")
	if err != nil {
		panic(err)
	}
	cls.slot = true
	in.oo.slot = cls
	defer func() {
		if _, err := in.Eval(ooLibScript); err != nil {
			panic("oo library bootstrap: " + err.Error())
		}
	}()
	names := func(l []*ooClass) []string {
		var out []string
		for _, c := range l {
			out = append(out, c.obj.name)
		}
		return out
	}
	findAll := func(in *Interp, list []string) ([]*ooClass, error) {
		var out []*ooClass
		for _, n := range list {
			c, err := in.ooFindClass(n)
			if err != nil {
				return nil, err
			}
			out = append(out, c)
		}
		return out, nil
	}
	mixin := &ooSlotImpl{name: "mixin", resolver: true,
		get: func(in *Interp, d *ooDef) []string {
			if d.cls != nil {
				return names(d.cls.mixins)
			}
			return names(d.obj.mixins)
		},
		set: func(in *Interp, d *ooDef, list []string) error {
			ms, err := findAll(in, list)
			if err != nil {
				return err
			}
			seen := map[*ooClass]bool{}
			for _, m := range ms {
				if seen[m] {
					return ooErr("TCL OO REPETITIOUS", "class should only be a direct mixin once")
				}
				seen[m] = true
				if m.obj != nil && m.obj == in.oo.object.obj {
					continue
				}
				if d.cls == m {
					return ooErr("TCL OO MIXINSELF", "may not mix a class into itself")
				}
				if d.cls != nil {
					for _, x := range expandClass(m) {
						if x == d.cls {
							return ooErr("TCL OO CIRCULARITY", "attempt to form circular dependency graph")
						}
					}
				}
			}
			if d.cls != nil {
				for _, m := range d.cls.mixins {
					m.mixinOf = removeClass(m.mixinOf, d.cls)
				}
				d.cls.mixins = ms
				for _, m := range ms {
					m.mixinOf = append(m.mixinOf, d.cls)
				}
				return nil
			}
			for _, m := range d.obj.mixins {
				m.mixinObjs = removeObj(m.mixinObjs, d.obj)
			}
			d.obj.mixins = ms
			for _, m := range ms {
				m.mixinObjs = append(m.mixinObjs, d.obj)
			}
			return nil
		}}
	filter := &ooSlotImpl{name: "filter",
		get: func(in *Interp, d *ooDef) []string {
			if d.cls != nil {
				return append([]string(nil), d.cls.filters...)
			}
			return append([]string(nil), d.obj.filters...)
		},
		set: func(in *Interp, d *ooDef, list []string) error {
			if d.cls != nil {
				d.cls.filters = append([]string(nil), list...)
			} else {
				d.obj.filters = append([]string(nil), list...)
			}
			return nil
		}}
	variable := &ooSlotImpl{name: "variable",
		get: func(in *Interp, d *ooDef) []string {
			switch {
			case d.cls != nil && d.priv:
				return append([]string(nil), d.cls.privVars...)
			case d.cls != nil:
				return append([]string(nil), d.cls.vars...)
			case d.priv:
				return append([]string(nil), d.obj.privVars...)
			}
			return append([]string(nil), d.obj.vars...)
		},
		set: func(in *Interp, d *ooDef, list []string) error {
			_, err := in.ooDefVariable(d, list, false)
			return err
		}}
	super := &ooSlotImpl{name: "superclass", class: true, resolver: true,
		get: func(in *Interp, d *ooDef) []string { return names(d.cls.supers) },
		set: func(in *Interp, d *ooDef, list []string) error {
			sup, err := findAll(in, list)
			if err != nil {
				return err
			}
			seen := map[*ooClass]bool{}
			for _, cl := range sup {
				if seen[cl] {
					return ooErr("TCL OO REPETITIOUS", "class should only be a direct superclass once")
				}
				seen[cl] = true
				for _, x := range expandClass(cl) {
					if x == d.cls {
						return ooErr("TCL OO CIRCULARITY", "attempt to form circular dependency graph")
					}
				}
			}
			if len(sup) == 0 && d.cls != in.oo.object {
				sup = []*ooClass{in.oo.object}
				// A metaclass stays a kind of oo::class.
				for _, x := range expandClass(d.cls) {
					if x == in.oo.class {
						sup = []*ooClass{in.oo.class}
					}
				}
			}
			for _, s := range d.cls.supers {
				s.subs = removeClass(s.subs, d.cls)
			}
			d.cls.supers = sup
			for _, s := range sup {
				s.subs = append(s.subs, d.cls)
			}
			return nil
		}}
	install := func(ns *namespace, impl *ooSlotImpl) {
		o, err := in.ooCreateObject(cls, ns.prefix()+impl.name, "")
		if err != nil {
			panic(err)
		}
		o.methods["Get"] = &ooMethod{name: "Get", ownerO: o, kind: "method", builtin: func(in *Interp, cc *ooCall, args []string) (string, error) {
			d, err := in.ooCurDef()
			if err != nil {
				return "", err
			}
			return JoinList(impl.get(in, d)), nil
		}}
		o.methods["Set"] = &ooMethod{name: "Set", ownerO: o, kind: "method", builtin: func(in *Interp, cc *ooCall, args []string) (string, error) {
			d, err := in.ooCurDef()
			if err != nil {
				return "", err
			}
			if len(args) != 1 {
				return "", wrongArgs(cc.disp() + " Set list")
			}
			l, err := SplitList(args[0])
			if err != nil {
				return "", err
			}
			return "", impl.set(in, d, l)
		}}
		if impl.resolver {
			o.methods["Resolve"] = &ooMethod{name: "Resolve", ownerO: o, kind: "method", builtin: func(in *Interp, cc *ooCall, args []string) (string, error) {
				if len(args) != 1 {
					return "", wrongArgs(cc.disp() + " Resolve list")
				}
				d, err := in.ooCurDef()
				if err != nil {
					return "", err
				}
				if cmd, _, ok := in.findCmdIn(d.ns, args[0]); ok {
					if cmd = in.followImport(cmd); cmd != nil && cmd.ooObj != nil {
						return cmd.ooObj.name, nil
					}
				}
				return args[0], nil
			}}
			o.methods["--default-operation"] = &ooMethod{name: "--default-operation", ownerO: o, kind: "forward", forward: []string{"my", "-set"}}
		}
	}
	install(in.oo.defNS, mixin)
	install(in.oo.defNS, filter)
	install(in.oo.defNS, variable)
	install(in.oo.defNS, super)
	install(in.oo.objNS, mixin)
	install(in.oo.objNS, filter)
	install(in.oo.objNS, variable)
}
