package severity

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

const Unknown = "UNKNOWN"

type ExtractRule struct {
	Type            string   `json:"type"`
	Path            []string `json:"path"`
	Pattern         string   `json:"pattern"`
	Group           int      `json:"group"`
	CaseInsensitive bool     `json:"case_insensitive"`
}

type RemapRule struct {
	Pattern         string `json:"pattern"`
	Value           string `json:"value"`
	CaseInsensitive bool   `json:"case_insensitive"`
}

type Rules struct {
	Extract []ExtractRule `json:"extract"`
	Remap   []RemapRule   `json:"remap"`
}

type compiledExtract struct {
	rule ExtractRule
	re   *regexp.Regexp
}

type compiledRemap struct {
	value string
	re    *regexp.Regexp
}

type Extractor struct {
	extract []compiledExtract
	remap   []compiledRemap
}

func Compile(raw json.RawMessage) *Extractor {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var rules Rules
	if err := json.Unmarshal(raw, &rules); err != nil {
		return nil
	}
	if len(rules.Extract) == 0 && len(rules.Remap) == 0 {
		return nil
	}

	e := &Extractor{}
	for _, rule := range rules.Extract {
		switch rule.Type {
		case "json":
			if len(rule.Path) == 0 {
				continue
			}
			e.extract = append(e.extract, compiledExtract{rule: rule})
		case "regex":
			re, err := compile(rule.Pattern, rule.CaseInsensitive)
			if err != nil {
				continue
			}
			e.extract = append(e.extract, compiledExtract{rule: rule, re: re})
		}
	}
	for _, rule := range rules.Remap {
		re, err := compile(`\A(?:`+rule.Pattern+`)\z`, rule.CaseInsensitive)
		if err != nil {
			continue
		}
		e.remap = append(e.remap, compiledRemap{value: rule.Value, re: re})
	}
	if len(e.extract) == 0 && len(e.remap) == 0 {
		return nil
	}
	return e
}

func compile(pattern string, caseInsensitive bool) (*regexp.Regexp, error) {
	if caseInsensitive {
		pattern = "(?i)" + pattern
	}
	return regexp.Compile(pattern)
}

func (e *Extractor) Apply(message string) string {
	if e == nil {
		return Unknown
	}

	value := ""
	for _, c := range e.extract {
		if c.rule.Type == "json" {
			value = extractJSON(message, c.rule.Path)
		} else {
			value = extractRegex(c.re, c.rule.Group, message)
		}
		if value != "" {
			break
		}
	}
	if value == "" {
		return Unknown
	}

	for _, r := range e.remap {
		if r.re.MatchString(value) {
			return r.value
		}
	}
	return value
}

func extractJSON(message string, path []string) string {
	trimmed := strings.TrimSpace(message)
	if !strings.HasPrefix(trimmed, "{") {
		return ""
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		return ""
	}

	var current any = doc
	for _, segment := range path {
		obj, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current, ok = obj[segment]
		if !ok {
			return ""
		}
	}
	switch v := current.(type) {
	case nil:
		return ""
	case string:
		return v
	case map[string]any, []any:
		return ""
	case float64:
		return fmt.Sprintf("%g", v)
	default:
		return fmt.Sprintf("%v", v)
	}
}

func extractRegex(re *regexp.Regexp, group int, message string) string {
	match := re.FindStringSubmatch(message)
	if match == nil {
		return ""
	}
	if group < 0 || group >= len(match) {
		return ""
	}
	return match[group]
}
