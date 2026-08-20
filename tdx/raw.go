package tdx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// RawValue retains the supplier's schema exactly. DecodeValue provides typed
// decoding without converting numeric strings to floating point implicitly.
type RawValue json.RawMessage

func (value RawValue) MarshalJSON() ([]byte, error) {
	if len(value) == 0 {
		return []byte("null"), nil
	}
	return slices.Clone(value), nil
}

func (value *RawValue) UnmarshalJSON(payload []byte) error {
	*value = append((*value)[:0], payload...)
	return nil
}

func (value RawValue) IsNull() bool {
	trimmed := bytes.TrimSpace(value)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

func DecodeValue[T any](value RawValue) (T, error) {
	var result T
	if value.IsNull() {
		return result, errors.New("TDX value is null")
	}
	decoder := json.NewDecoder(bytes.NewReader(value))
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		return result, err
	}
	return result, nil
}

type Record map[string]json.RawMessage

func valueRecord(response Response) (Record, error) {
	if len(response.Value) == 0 || bytes.Equal(bytes.TrimSpace(response.Value), []byte("null")) {
		return nil, nil
	}
	var record Record
	if err := json.Unmarshal(response.Value, &record); err != nil {
		return nil, fmt.Errorf("decode TDX object value: %w", err)
	}
	return record, nil
}

func valueRaw(response Response) RawValue {
	return append(RawValue(nil), response.Value...)
}

// SelectFields performs tqcenter.filter_dict_by_fields semantics: matching is
// case-insensitive while supplier key spelling and ordering intent are kept.
func SelectFields(record Record, fields []string) Record {
	if record == nil {
		return nil
	}
	normalized := normalizeFields(fields)
	if len(normalized) == 0 {
		clone := make(Record, len(record))
		for key, value := range record {
			clone[key] = append(json.RawMessage(nil), value...)
		}
		return clone
	}
	keys := make(map[string]string, len(record))
	for key := range record {
		keys[strings.ToLower(key)] = key
	}
	result := make(Record)
	for _, field := range normalized {
		if key, exists := keys[strings.ToLower(field)]; exists {
			result[key] = append(json.RawMessage(nil), record[key]...)
		}
	}
	return result
}

func normalizeFields(fields []string) []string {
	result := make([]string, 0, len(fields))
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field != "" {
			result = append(result, field)
		}
	}
	return result
}

func validateNonEmpty(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return &ValidationError{Field: field, Message: "must not be empty"}
	}
	return nil
}

func validateInstruments(field string, instruments []Instrument) error {
	if len(instruments) == 0 {
		return &ValidationError{Field: field, Message: "must not be empty"}
	}
	for index, instrument := range instruments {
		if strings.TrimSpace(string(instrument)) == "" {
			return &ValidationError{Field: fmt.Sprintf("%s[%d]", field, index), Message: "must not be empty"}
		}
	}
	return nil
}

func instrumentStrings(instruments []Instrument) []string {
	result := make([]string, len(instruments))
	for index, instrument := range instruments {
		result[index] = string(instrument)
	}
	return result
}

func fieldStrings(fields []FieldCode) []string {
	result := make([]string, len(fields))
	for index, field := range fields {
		result[index] = string(field)
	}
	return normalizeFields(result)
}
