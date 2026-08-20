package tdx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type Instrument string
type FieldCode string
type VendorFields map[string]json.RawMessage

func ParseInstrument(value string) (Instrument, error) {
	value = strings.TrimSpace(value)
	parts := strings.Split(value, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", &ValidationError{Field: "instrument", Message: fmt.Sprintf("%q must include a market suffix", value)}
	}
	return Instrument(value), nil
}

func MustInstrument(value string) Instrument {
	instrument, err := ParseInstrument(value)
	if err != nil {
		panic(err)
	}
	return instrument
}

type Period string

const (
	Period1Minute  Period = "1m"
	Period5Minute  Period = "5m"
	Period10Minute Period = "10m"
	Period15Minute Period = "15m"
	Period30Minute Period = "30m"
	Period1Hour    Period = "1h"
	PeriodDay      Period = "1d"
	PeriodWeek     Period = "1w"
	PeriodMonth    Period = "1mon"
	PeriodQuarter  Period = "1q"
	PeriodYear     Period = "1y"
	Period45Day    Period = "45d"
	PeriodTick     Period = "tick"
)

type Adjustment string

const (
	AdjustmentNone  Adjustment = "none"
	AdjustmentFront Adjustment = "front"
	AdjustmentBack  Adjustment = "back"
)

type FormulaType int

const (
	FormulaIndicator         FormulaType = 0
	FormulaSelector          FormulaType = 1
	FormulaExpert            FormulaType = 2
	FormulaLatestFinancial   FormulaType = 3
	FormulaRealtimeSelection FormulaType = 4
	FormulaLogicalSelection  FormulaType = 5
)

type TimeRange struct {
	Start time.Time
	End   time.Time
}

func formatTDXTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format("2006-01-02 15:04:05")
}

// Decimal preserves the supplier's original numeric text. Invalid supplier
// sentinels such as "--" remain visible instead of becoming zero.
type Decimal struct {
	Raw   string
	Valid bool
}

func NewDecimal(raw string) Decimal {
	raw = strings.TrimSpace(raw)
	valid := raw != "" && raw != "--"
	if valid {
		_, err := strconv.ParseFloat(raw, 64)
		valid = err == nil
	}
	return Decimal{Raw: raw, Valid: valid}
}

func (decimal *Decimal) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		*decimal = Decimal{}
		return nil
	}
	var raw string
	if len(trimmed) > 0 && trimmed[0] == '"' {
		if err := json.Unmarshal(trimmed, &raw); err != nil {
			return err
		}
	} else {
		raw = string(trimmed)
	}
	*decimal = NewDecimal(raw)
	return nil
}

func (decimal Decimal) MarshalJSON() ([]byte, error) {
	if decimal.Raw == "" {
		return []byte("null"), nil
	}
	return json.Marshal(decimal.Raw)
}

func (decimal Decimal) String() string {
	return decimal.Raw
}

func (decimal Decimal) Float64() (float64, error) {
	if !decimal.Valid {
		return 0, errors.New("decimal is not a valid number")
	}
	return strconv.ParseFloat(decimal.Raw, 64)
}

func (decimal Decimal) Int64() (int64, error) {
	if !decimal.Valid {
		return 0, errors.New("decimal is not a valid number")
	}
	return strconv.ParseInt(decimal.Raw, 10, 64)
}

type ScalarKind uint8

const (
	ScalarMissing ScalarKind = iota
	ScalarText
	ScalarNumber
	ScalarBoolean
)

type Scalar struct {
	Raw  string
	Kind ScalarKind
}

func scalarFromJSON(raw json.RawMessage) Scalar {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return Scalar{Kind: ScalarMissing}
	}
	if trimmed[0] == '"' {
		var text string
		if json.Unmarshal(trimmed, &text) != nil {
			return Scalar{Raw: string(trimmed), Kind: ScalarText}
		}
		if _, err := strconv.ParseFloat(text, 64); err == nil && text != "" {
			return Scalar{Raw: text, Kind: ScalarNumber}
		}
		return Scalar{Raw: text, Kind: ScalarText}
	}
	if bytes.Equal(trimmed, []byte("true")) || bytes.Equal(trimmed, []byte("false")) {
		return Scalar{Raw: string(trimmed), Kind: ScalarBoolean}
	}
	if _, err := strconv.ParseFloat(string(trimmed), 64); err == nil {
		return Scalar{Raw: string(trimmed), Kind: ScalarNumber}
	}
	return Scalar{Raw: string(trimmed), Kind: ScalarText}
}

type FieldRow struct {
	Date   string
	Values map[FieldCode]Scalar
}

type FieldTable struct {
	Columns []FieldCode
	Rows    []FieldRow
}
