package worker

import (
	"bytes"
	"encoding/json"
	"sort"
)

// OutputJSONSchemaText is the contract's schema as JSON, or nil without one.
// An object's properties are written in the order its "required" list names
// them, not sorted as encoding/json writes a map: a model fills the fields in
// the order it reads them, so the contract decides what is written, and so
// shown or spoken, first.
func OutputJSONSchemaText(contract OutputContract) (json.RawMessage, error) {
	schema := OutputJSONSchema(contract)
	if schema == nil {
		return nil, nil
	}
	var out bytes.Buffer
	if err := writeSchema(&out, schema); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func writeSchema(out *bytes.Buffer, value any) error {
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		required, _ := typed["required"].([]string)
		out.WriteByte('{')
		for index, key := range keys {
			if index > 0 {
				out.WriteByte(',')
			}
			if err := writeSchema(out, key); err != nil {
				return err
			}
			out.WriteByte(':')
			properties, isProperties := typed[key].(map[string]any)
			if key != "properties" || !isProperties {
				if err := writeSchema(out, typed[key]); err != nil {
					return err
				}
				continue
			}
			if err := writeProperties(out, properties, required); err != nil {
				return err
			}
		}
		out.WriteByte('}')
		return nil
	case []any:
		out.WriteByte('[')
		for index, item := range typed {
			if index > 0 {
				out.WriteByte(',')
			}
			if err := writeSchema(out, item); err != nil {
				return err
			}
		}
		out.WriteByte(']')
		return nil
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		out.Write(encoded)
		return nil
	}
}

// writeProperties writes the named properties first, in that order, then any
// others sorted.
func writeProperties(out *bytes.Buffer, properties map[string]any, first []string) error {
	order := make([]string, 0, len(properties))
	seen := make(map[string]bool, len(properties))
	for _, key := range first {
		if _, ok := properties[key]; ok && !seen[key] {
			seen[key] = true
			order = append(order, key)
		}
	}
	rest := make([]string, 0)
	for key := range properties {
		if !seen[key] {
			rest = append(rest, key)
		}
	}
	sort.Strings(rest)
	out.WriteByte('{')
	for index, key := range append(order, rest...) {
		if index > 0 {
			out.WriteByte(',')
		}
		if err := writeSchema(out, key); err != nil {
			return err
		}
		out.WriteByte(':')
		if err := writeSchema(out, properties[key]); err != nil {
			return err
		}
	}
	out.WriteByte('}')
	return nil
}
