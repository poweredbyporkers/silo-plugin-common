package steps

import "io"

type Progressor interface {
	Progress(phase string, done, total int)
}

func report(out io.Writer, phase string, done, total int) {
	if p, ok := out.(Progressor); ok {
		p.Progress(phase, done, total)
	}
}
