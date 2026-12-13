package datasources

const (
	MaxReadBytes     = 32 << 20
	MaxPageReadBytes = 4 * MaxPageBytes
)

type ReadBudget struct {
	limit int
	used  int
	rows  int
}

func NewReadBudget(limit int) *ReadBudget {
	return &ReadBudget{limit: limit}
}

func (b *ReadBudget) Take(values []any) bool {
	if b.limit <= 0 {
		return true
	}
	size := 16
	for _, v := range values {
		size += 4 + ValueSize(v)
	}
	if b.rows > 0 && b.used+size > b.limit {
		return false
	}
	b.used += size
	b.rows++
	return true
}
