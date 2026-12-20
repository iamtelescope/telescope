package datasources

import (
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type TimeRange struct {
	From time.Time
	To   time.Time
}

func (r TimeRange) Duration() time.Duration {
	if r.From.IsZero() || r.To.IsZero() {
		return 0
	}
	return r.To.Sub(r.From)
}

func (r TimeRange) Contains(t time.Time) bool {
	return !t.Before(r.From) && t.Before(r.To)
}

func (r TimeRange) FromMilli() int64 { return r.From.UnixMilli() }
func (r TimeRange) ToMilli() int64   { return r.To.UnixMilli() }

func (r TimeRange) FromMicroCeil() int64 { return ceilDiv(r.From.UnixNano(), 1000) }
func (r TimeRange) ToMicroCeil() int64   { return ceilDiv(r.To.UnixNano(), 1000) }

func (r TimeRange) FromSecondFloor() int64 { return floorDiv(r.From.UnixNano(), int64(time.Second)) }
func (r TimeRange) ToSecondCeil() int64    { return ceilDiv(r.To.UnixNano(), int64(time.Second)) }

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && a < 0 {
		q--
	}
	return q
}

func ceilDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && a > 0 {
		q++
	}
	return q
}

type ReadInput struct {
	Columns         string
	Query           string
	RawQuery        string
	Range           TimeRange
	Limit           int
	MaxBytes        int
	GroupBy         string
	Step            time.Duration
	WholeWindow     bool
	MaxGroups       int
	ContextColumns  map[string]any
	WithSQL         bool
	FacetColumns    []string
	FacetLimit      int
	FacetKeys       int
	NarrowQuery     string
	FacetKey        *string
	FacetSearch     string
	FacetSearchLike bool
	AllFacetValues  bool
	FacetWindows    bool
	FacetAnchor     time.Time
	RowFacets       bool
	OldestFirst     bool
}

var RelativeTimeRe = regexp.MustCompile(`^now(?:-(\d+)([dhms]))?$`)

var errTimeValue = errors.New("Invalid value given. Expect int timestamp or related str")

const ErrRangeOrder = "The start must be before the end."

const ErrTimeBounds = "Expected a time between 1970-01-01 and 2262-01-01."

var (
	minTime = time.Unix(0, 0).UTC()
	maxTime = time.Date(2262, 1, 1, 0, 0, 0, 0, time.UTC)
)

func WithinTimeBounds(t time.Time) bool {
	return !t.Before(minTime) && !t.After(maxTime)
}

func fromMillis(n int64) (time.Time, error) {
	if n < minTime.UnixMilli() || n > maxTime.UnixMilli() {
		return time.Time{}, errTimeValue
	}
	return time.UnixMilli(n).UTC(), nil
}

var relativeUnits = map[string]time.Duration{
	"d": 24 * time.Hour,
	"h": time.Hour,
	"m": time.Minute,
	"s": time.Second,
}

func ParseTimeValue(raw json.RawMessage, now time.Time) (time.Time, error) {
	raw = json.RawMessage(strings.TrimSpace(string(raw)))
	if len(raw) == 0 {
		return time.Time{}, errors.New("time value is empty")
	}
	if raw[0] != '"' {
		var n int64
		if err := json.Unmarshal(raw, &n); err == nil {
			return fromMillis(n)
		}
		var f float64
		if err := json.Unmarshal(raw, &f); err == nil {
			if math.IsNaN(f) || f < float64(minTime.UnixMilli()) || f > float64(maxTime.UnixMilli()) {
				return time.Time{}, errTimeValue
			}
			return fromMillis(int64(f))
		}
		return time.Time{}, errTimeValue
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return time.Time{}, errTimeValue
	}
	return ParseTimeString(s, now)
}

func ParseTimeString(value string, now time.Time) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, errors.New("time value is empty")
	}
	if n, err := strconv.ParseInt(value, 10, 64); err == nil {
		return fromMillis(n)
	}
	m := RelativeTimeRe.FindStringSubmatch(value)
	if m == nil {
		return time.Time{}, errTimeValue
	}
	now = now.UTC()
	if m[1] == "" {
		return now, nil
	}
	unit := relativeUnits[m[2]]
	count, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || count > int64(math.MaxInt64/unit) {
		return time.Time{}, errTimeValue
	}
	t := now.Add(-time.Duration(count) * unit)
	if !WithinTimeBounds(t) {
		return time.Time{}, errTimeValue
	}
	return t, nil
}

func IsBlankJSON(raw json.RawMessage) bool {
	t := strings.TrimSpace(string(raw))
	return t == "" || t == "null" || t == `""`
}

func ParseTimeField(raw json.RawMessage, field string, now time.Time) (time.Time, FieldErrors) {
	t, err := ParseTimeValue(raw, now)
	if err != nil {
		return time.Time{}, FieldErrors{field: err.Error()}
	}
	return t, nil
}

func ParseRangeFields(from, to json.RawMessage, now time.Time) (TimeRange, FieldErrors) {
	errs := FieldErrors{}
	var r TimeRange
	if IsBlankJSON(from) {
		errs["from"] = "This field may not be blank."
	} else if t, fe := ParseTimeField(from, "from", now); fe != nil {
		errs["from"] = fe["from"]
	} else {
		r.From = t
	}
	if IsBlankJSON(to) {
		errs["to"] = "This field may not be blank."
	} else if t, fe := ParseTimeField(to, "to", now); fe != nil {
		errs["to"] = fe["to"]
	} else {
		r.To = t
	}
	if len(errs) == 0 && !r.From.Before(r.To) {
		errs["from"] = ErrRangeOrder
	}
	if len(errs) > 0 {
		return TimeRange{}, errs
	}
	return r, nil
}
