package datasources

func Where(timeClause, filter, raw string) string {
	out := timeClause
	for _, c := range []string{filter, raw} {
		if c != "" && c != "true" {
			out += " AND (" + c + ")"
		}
	}
	return out
}
