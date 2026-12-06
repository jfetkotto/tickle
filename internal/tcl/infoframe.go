package tcl

import "strconv"

// infoFrame implements info frame.
func (in *Interp) infoFrame(a []string) (string, error) {
	if len(a) > 1 {
		return "", wrongArgs("info frame ?number?")
	}
	return strconv.Itoa(in.cur.level), nil
}
