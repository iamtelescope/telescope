package common

type TokenScope struct {
	Global          []string
	Sources         ObjectScope
	Connections     ObjectScope
	ServiceAccounts ObjectScope
}

type ObjectScope struct {
	All  []string
	ByID map[int64][]string
}

func (o ObjectScope) Permissions(id int64) []string {
	out := append([]string{}, o.All...)
	return append(out, o.ByID[id]...)
}
