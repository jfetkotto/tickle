package tcl

func (in *Interp) traceCmdChange(add bool, kind, name string, ops []string, cmd string) error {
	return errorf("trace %s is not supported", kind)
}

func (in *Interp) traceCmdInfo(kind, name string) (string, error) {
	return "", errorf("trace %s is not supported", kind)
}
