package intune

import (
	"encoding/xml"
	"fmt"
	"math"
	"sort"
	"strings"
)

// plistKeys writes settings as the keys of a property list dict, with no
// <plist> or <dict> around them: the form Intune takes for an app's
// preferences on a Mac.
func plistKeys(settings map[string]any) (string, error) {
	var b strings.Builder
	if err := writeDict(&b, settings); err != nil {
		return "", err
	}
	return b.String(), nil
}

func writeDict(b *strings.Builder, m map[string]any) error {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString("<key>" + escape(k) + "</key>")
		if err := writeValue(b, m[k]); err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
	}
	return nil
}

func writeValue(b *strings.Builder, v any) error {
	switch t := v.(type) {
	case string:
		b.WriteString("<string>" + escape(t) + "</string>")
	case bool:
		if t {
			b.WriteString("<true/>")
		} else {
			b.WriteString("<false/>")
		}
	case int:
		fmt.Fprintf(b, "<integer>%d</integer>", t)
	case float64:
		if t == math.Trunc(t) {
			fmt.Fprintf(b, "<integer>%d</integer>", int64(t))
		} else {
			fmt.Fprintf(b, "<real>%g</real>", t)
		}
	case []any:
		b.WriteString("<array>")
		for _, e := range t {
			if err := writeValue(b, e); err != nil {
				return err
			}
		}
		b.WriteString("</array>")
	case map[string]any:
		b.WriteString("<dict>")
		if err := writeDict(b, t); err != nil {
			return err
		}
		b.WriteString("</dict>")
	default:
		return fmt.Errorf("a %T has no property list form", v)
	}
	return nil
}

func escape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
