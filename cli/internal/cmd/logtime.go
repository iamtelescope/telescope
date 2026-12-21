package cmd

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/cli/internal/errs"
)

const displayTime = "2006-01-02T15:04:05.000Z07:00"

var (
	durationPart = regexp.MustCompile(`^([0-9]+)(ms|d|h|m|s)`)
	localForms   = []string{"2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999", "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"}
)

func parseLogDuration(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("an empty duration")
	}
	var total time.Duration
	for s != "" {
		m := durationPart.FindStringSubmatch(s)
		if m == nil {
			return 0, fmt.Errorf("%q is not a duration such as 90s, 15m, 1h30m or 2d", raw)
		}
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("%q is too large", raw)
		}
		unit := map[string]time.Duration{"ms": time.Millisecond, "s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[m[2]]
		if n > int64(100*365*24*time.Hour/unit) {
			return 0, fmt.Errorf("%q is too large", raw)
		}
		total += time.Duration(n) * unit
		s = s[len(m[0]):]
	}
	return total, nil
}

func loadZone(name string) (*time.Location, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "local":
		return time.Local, nil
	case "utc", "z":
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("--tz %q is not a time zone; use a name such as Europe/Berlin, UTC or local", name)
	}
	return loc, nil
}

func logTimeArg(flag, raw string, loc *time.Location) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if rest, ok := strings.CutPrefix(s, "now"); ok {
		if rest == "" {
			return "now", nil
		}
		sign := rest[0]
		if sign != '-' {
			return "", fmt.Errorf("--%s %q: write now or now-1h30m", flag, raw)
		}
		d, err := parseLogDuration(rest[1:])
		if err != nil {
			return "", fmt.Errorf("--%s: %v", flag, err)
		}
		if d%time.Second != 0 {
			return "", fmt.Errorf("--%s %q: the server counts whole seconds", flag, raw)
		}
		return fmt.Sprintf("now%c%ds", sign, d/time.Second), nil
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC().Format(time.RFC3339Nano), nil
	}
	for _, form := range localForms {
		t, err := time.ParseInLocation(form, s, loc)
		if err != nil {
			continue
		}
		if err := wallClock(t, s, form, loc); err != nil {
			return "", fmt.Errorf("--%s: %v", flag, err)
		}
		return t.UTC().Format(time.RFC3339Nano), nil
	}
	return "", fmt.Errorf("--%s %q is not a time: write now-1h, an RFC 3339 time, or a local time such as 2026-12-20 14:30 (in --tz)", flag, raw)
}

func wallClock(t time.Time, raw, form string, loc *time.Location) error {
	wall, err := time.Parse(form, raw)
	if err != nil {
		return err
	}
	same := func(x time.Time) bool {
		x = x.In(loc)
		return x.Year() == wall.Year() && x.YearDay() == wall.YearDay() && x.Hour() == wall.Hour() &&
			x.Minute() == wall.Minute() && x.Second() == wall.Second() && x.Nanosecond() == wall.Nanosecond()
	}
	if !same(t) {
		return fmt.Errorf("%s does not exist in %s: the clocks were moved forward; give the time with an offset, such as 2026-03-29T03:30:00+02:00", raw, loc)
	}
	for _, shift := range []time.Duration{-2 * time.Hour, -time.Hour, -30 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour} {
		if same(t.Add(shift)) {
			return fmt.Errorf("%s happens twice in %s: the clocks were moved back; give the time with an offset, such as 2026-10-25T02:30:00+01:00", raw, loc)
		}
	}
	return nil
}

type window struct {
	since    time.Duration
	from, to string
	tz       string
}

func (w *window) flags(c *cobra.Command, withEnd bool) {
	fs := c.Flags()
	fs.StringVar(&w.from, "from", "", "Start of the window: now-1h, an RFC 3339 time, or a local time such as 2026-12-20 14:30 (in --tz)")
	if withEnd {
		fs.StringVar(&w.to, "to", "", "End of the window, in the same forms as --from (default: now)")
	}
	fs.Var(durationFlag{&w.since}, "since", "The last period, such as 15m, 1h30m or 2d")
	fs.StringVar(&w.tz, "tz", "", "Time zone of local times, in and out: a name such as Europe/Berlin, UTC or local (default: local)")
}

func (w *window) resolve() (start, end string, loc *time.Location, err error) {
	loc, err = loadZone(w.tz)
	if err != nil {
		return "", "", nil, errs.Usage(err.Error())
	}
	if w.since != 0 && w.from != "" {
		return "", "", nil, errs.Usage("Use --since or --from, not both.")
	}
	if w.since < 0 {
		return "", "", nil, errs.Usage("--since must be positive.")
	}
	if w.since > 0 {
		if w.since%time.Second != 0 {
			return "", "", nil, errs.Usage("--since: the server counts whole seconds.")
		}
		start = fmt.Sprintf("now-%ds", w.since/time.Second)
	} else if start, err = logTimeArg("from", w.from, loc); err != nil {
		return "", "", nil, errs.Usage(err.Error())
	}
	if end, err = logTimeArg("to", w.to, loc); err != nil {
		return "", "", nil, errs.Usage(err.Error())
	}
	return start, end, loc, nil
}

type durationFlag struct{ d *time.Duration }

func (f durationFlag) String() string {
	if f.d == nil || *f.d == 0 {
		return ""
	}
	return f.d.String()
}

func (f durationFlag) Set(raw string) error {
	d, err := parseLogDuration(raw)
	if err != nil {
		return err
	}
	*f.d = d
	return nil
}

func (durationFlag) Type() string { return "duration" }
