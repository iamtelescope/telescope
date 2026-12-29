package sources

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

type Data interface {
	dataKind() string
}

type ClickhouseData struct {
	Database             string `json:"database"`
	Table                string `json:"table"`
	Settings             string `json:"settings,omitempty"`
	OrderBy              string `json:"order_by,omitempty"`
	RowFilter            string `json:"row_filter,omitempty"`
	GraphWindowSeconds   int    `json:"graph_window_seconds,omitempty"`
	GraphParallelQueries int    `json:"graph_parallel_queries,omitempty"`
}

type StarrocksData struct {
	Catalog              string `json:"catalog"`
	Database             string `json:"database"`
	Table                string `json:"table"`
	Settings             string `json:"settings,omitempty"`
	OrderBy              string `json:"order_by,omitempty"`
	RowFilter            string `json:"row_filter,omitempty"`
	GraphWindowSeconds   int    `json:"graph_window_seconds,omitempty"`
	GraphParallelQueries int    `json:"graph_parallel_queries,omitempty"`
}

type DockerData struct {
	RowFilter string `json:"row_filter,omitempty"`
}

type KubernetesData struct {
	NamespaceLabelSelector string `json:"namespace_label_selector"`
	NamespaceFieldSelector string `json:"namespace_field_selector"`
	PodLabelSelector       string `json:"pod_label_selector"`
	PodFieldSelector       string `json:"pod_field_selector"`
	Namespace              string `json:"namespace"`
	MaxStreams             int    `json:"max_streams"`
	RowFilter              string `json:"row_filter,omitempty"`
}

func (*ClickhouseData) dataKind() string { return "clickhouse" }
func (*StarrocksData) dataKind() string  { return "starrocks" }
func (*DockerData) dataKind() string     { return "docker" }
func (*KubernetesData) dataKind() string { return "kubernetes" }

func NewData(kind string) Data {
	switch kind {
	case "clickhouse":
		return &ClickhouseData{}
	case "starrocks":
		return &StarrocksData{}
	case "docker":
		return &DockerData{}
	case "kubernetes":
		return &KubernetesData{}
	default:
		return nil
	}
}

func dataIsNil(d Data) bool {
	switch v := d.(type) {
	case nil:
		return true
	case *ClickhouseData:
		return v == nil
	case *StarrocksData:
		return v == nil
	case *DockerData:
		return v == nil
	case *KubernetesData:
		return v == nil
	default:
		return false
	}
}

type Column struct {
	Name         string
	DisplayName  string
	Type         string
	Autocomplete bool
	Suggest      bool
	JSONString   bool
	GroupBy      bool
	Facet        bool
	Values       []string
	Description  string
}

type SeverityRules struct {
	Extract []SeverityExtractRule `json:"extract"`
	Remap   []SeverityRemapRule   `json:"remap"`
}

type SeverityExtractRule struct {
	Type            string   `json:"type"`
	Path            []string `json:"path,omitempty"`
	Pattern         string   `json:"pattern,omitempty"`
	Group           int      `json:"group,omitempty"`
	CaseInsensitive bool     `json:"case_insensitive,omitempty"`
}

type SeverityRemapRule struct {
	Pattern         string `json:"pattern"`
	Value           string `json:"value"`
	CaseInsensitive bool   `json:"case_insensitive"`
}

type storedColumn struct {
	DisplayName  string       `json:"display_name"`
	Type         string       `json:"type"`
	Values       storedValues `json:"values,omitempty"`
	Autocomplete bool         `json:"autocomplete"`
	Suggest      bool         `json:"suggest"`
	JSONString   bool         `json:"jsonstring"`
	GroupBy      bool         `json:"group_by"`
	Facet        bool         `json:"facet,omitempty"`
	Description  string       `json:"description,omitempty"`
}

type storedValues []string

func (v *storedValues) UnmarshalJSON(raw []byte) error {
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		*v = list
		return nil
	}
	var joined string
	if err := json.Unmarshal(raw, &joined); err != nil {
		return err
	}
	*v = splitList(joined)
	return nil
}

func splitList(s string) []string {
	out := []string{}
	for _, part := range strings.Split(s, ",") {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func encodeData(kind string, d Data) ([]byte, error) {
	if dataIsNil(d) {
		d = NewData(kind)
	}
	encoded, err := json.Marshal(d)
	if err != nil {
		return nil, fmt.Errorf("sources: encode data: %w", err)
	}
	return encoded, nil
}

func decodeStoredData(kind string, raw []byte) (Data, error) {
	d := NewData(kind)
	if d == nil {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedKind, kind)
	}
	if len(raw) == 0 || string(raw) == "null" {
		return d, nil
	}
	if err := json.Unmarshal(raw, d); err != nil {
		return nil, fmt.Errorf("sources: decode stored data: %w", err)
	}
	return d, nil
}

func encodeColumns(cols []Column) ([]byte, error) {
	stored := make(map[string]storedColumn, len(cols))
	for _, c := range cols {
		stored[c.Name] = storedColumn{
			DisplayName:  c.DisplayName,
			Type:         c.Type,
			Values:       storedValues(c.Values),
			Autocomplete: c.Autocomplete,
			Suggest:      c.Suggest,
			JSONString:   c.JSONString,
			GroupBy:      c.GroupBy,
			Facet:        c.Facet,
			Description:  c.Description,
		}
	}
	encoded, err := json.Marshal(stored)
	if err != nil {
		return nil, fmt.Errorf("sources: encode columns: %w", err)
	}
	return encoded, nil
}

func decodeStoredColumns(raw []byte) ([]Column, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return []Column{}, nil
	}
	var stored map[string]storedColumn
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, fmt.Errorf("sources: decode stored columns: %w", err)
	}
	out := make([]Column, 0, len(stored))
	for name, c := range stored {
		values := []string(c.Values)
		if values == nil {
			values = []string{}
		}
		out = append(out, Column{
			Name:         name,
			DisplayName:  c.DisplayName,
			Type:         c.Type,
			Autocomplete: c.Autocomplete,
			Suggest:      c.Suggest,
			JSONString:   c.JSONString,
			GroupBy:      c.GroupBy,
			Facet:        c.Facet,
			Values:       values,
			Description:  c.Description,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func encodeSeverityRules(r *SeverityRules) ([]byte, error) {
	if r == nil {
		return nil, nil
	}
	encoded, err := json.Marshal(r)
	if err != nil {
		return nil, fmt.Errorf("sources: encode severity rules: %w", err)
	}
	return encoded, nil
}

func decodeStoredSeverityRules(raw []byte) (*SeverityRules, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var r SeverityRules
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("sources: decode stored severity rules: %w", err)
	}
	return &r, nil
}

func decodeStoredStringList(raw []byte) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return []string{}, nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("sources: decode stored list: %w", err)
	}
	return out, nil
}
