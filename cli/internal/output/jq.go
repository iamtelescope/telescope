package output

import (
	"fmt"
	"io"

	"github.com/itchyny/gojq"
)

type JQError struct {
	Err error
}

func (e *JQError) Error() string { return "--jq: " + e.Err.Error() }

func CompileJQ(expr string) (*gojq.Code, error) {
	q, err := gojq.Parse(expr)
	if err != nil {
		return nil, &JQError{Err: err}
	}
	code, err := gojq.Compile(q)
	if err != nil {
		return nil, &JQError{Err: err}
	}
	return code, nil
}

func (p *Printer) jq(env any) error {
	code, err := CompileJQ(p.Opts.JQ)
	if err != nil {
		return err
	}
	iter := code.Run(env)
	for {
		v, ok := iter.Next()
		if !ok {
			return nil
		}
		if err, isErr := v.(error); isErr {
			if halt, ok := err.(*gojq.HaltError); ok && halt.Value() == nil {
				return nil
			}
			return &JQError{Err: err}
		}
		if s, ok := v.(string); ok {
			text := s
			if p.Opts.TTY {
				text = Sanitize(s, true)
			}
			if _, err := io.WriteString(p.Out, text+"\n"); err != nil {
				return err
			}
			continue
		}
		if err := p.writeJSON(v, false); err != nil {
			return fmt.Errorf("--jq: %w", err)
		}
	}
}
