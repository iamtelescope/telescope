package query

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"hash/maphash"
	"reflect"
	"slices"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

const (
	tailLookbackRows  = 1000
	tailLookbackBytes = 4 << 20
)

type sentRow struct {
	time time.Time
	hash uint64
	size int
}

type sentRows struct {
	lookback time.Duration
	seed     maphash.Seed
	floor    time.Time
	resumed  datasources.StreamCursor
	rows     []sentRow
}

func newSentRows(lookback time.Duration, cursor datasources.StreamCursor) *sentRows {
	return &sentRows{lookback: lookback, seed: maphash.MakeSeed(), floor: cursor.Time, resumed: cursor}
}

func (s *sentRows) since(from time.Time) int {
	n := s.resumed.Seen
	for _, r := range s.rows {
		if !r.time.Before(from) {
			n++
		}
	}
	return n
}

func (s *sentRows) fresh(rows []datasources.Row) []datasources.Row {
	counts := make(map[uint64]int, len(s.rows))
	for _, r := range s.rows {
		counts[r.hash]++
	}
	out := make([]datasources.Row, 0, len(rows))
	for _, r := range rows {
		if r.Time.Before(s.floor) {
			continue
		}
		hash := s.hash(r)
		if counts[hash] > 0 {
			counts[hash]--
			continue
		}
		size := 0
		for _, v := range r.Values {
			size += datasources.ValueSize(v)
		}
		s.rows = append(s.rows, sentRow{time: r.Time, hash: hash, size: size})
		if s.resumed.Seen > 0 && r.Time.Equal(s.resumed.Time) {
			s.resumed.Seen--
			continue
		}
		out = append(out, r)
	}
	s.resumed.Seen = 0
	return out
}

func (s *sentRows) trim(newest time.Time) {
	floor := newest.Add(-s.lookback)
	if floor.Before(s.floor) {
		floor = s.floor
	}
	slices.SortStableFunc(s.rows, func(a, b sentRow) int { return b.time.Compare(a.time) })
	size := 0
	for i, r := range s.rows {
		size += r.size
		if i < tailLookbackRows && size <= tailLookbackBytes {
			continue
		}
		if above := r.time.Add(time.Nanosecond); above.After(floor) {
			floor = above
		}
		break
	}
	if floor.After(newest) {
		floor = newest
	}
	s.floor = floor
	s.rows = slices.DeleteFunc(s.rows, func(r sentRow) bool { return r.time.Before(floor) })
}

func (s *sentRows) hash(r datasources.Row) uint64 {
	var h maphash.Hash
	h.SetSeed(s.seed)
	hashValue(&h, r.Time)
	for _, v := range r.Values {
		hashValue(&h, v)
	}
	return h.Sum64()
}

func hashValue(h *maphash.Hash, v any) {
	switch x := v.(type) {
	case nil:
		_ = h.WriteByte(0)
		return
	case string:
		hashText(h, x)
		return
	case time.Time:
		hashInt(h, x.Unix())
		hashInt(h, int64(x.Nanosecond()))
		return
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer && rv.IsNil() {
		_ = h.WriteByte(0)
		return
	}
	if x, ok := v.(fmt.Stringer); ok {
		hashText(h, x.String())
		return
	}
	switch rv.Kind() {
	case reflect.Pointer:
		hashValue(h, rv.Elem().Interface())
	case reflect.Slice, reflect.Array:
		hashInt(h, int64(rv.Len()))
		for i := range rv.Len() {
			hashValue(h, rv.Index(i).Interface())
		}
	case reflect.Map:
		keys := rv.MapKeys()
		slices.SortFunc(keys, func(a, b reflect.Value) int {
			return cmp.Compare(fmt.Sprint(a.Interface()), fmt.Sprint(b.Interface()))
		})
		hashInt(h, int64(len(keys)))
		for _, k := range keys {
			hashValue(h, k.Interface())
			hashValue(h, rv.MapIndex(k).Interface())
		}
	default:
		hashText(h, fmt.Sprintf("%T %v", v, v))
	}
}

func hashInt(h *maphash.Hash, n int64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(n))
	_, _ = h.Write(b[:])
}

func hashText(h *maphash.Hash, s string) {
	hashInt(h, int64(len(s)))
	_, _ = h.WriteString(s)
}
