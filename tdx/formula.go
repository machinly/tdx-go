package tdx

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

type FormulaBar struct {
	Date   string  `json:"Date"`
	Amount float64 `json:"Amount"`
	Volume float64 `json:"Volume"`
	Close  float64 `json:"Close"`
	Open   float64 `json:"Open"`
	High   float64 `json:"High"`
	Low    float64 `json:"Low"`
}

// FormatFormulaData translates MarketData into the six-column row format
// accepted by TdxFuncMain type=0.
func FormatFormulaData(data MarketData) (map[Instrument][]FormulaBar, error) {
	result := make(map[Instrument][]FormulaBar, len(data.Series))
	for instrument, series := range data.Series {
		fields := make(map[string][]Scalar, len(series.Fields))
		for name, values := range series.Fields {
			fields[strings.ToLower(string(name))] = values
		}
		required := []string{"amount", "volume", "close", "open", "high", "low"}
		for _, name := range required {
			if _, exists := fields[name]; !exists {
				return nil, &ValidationError{Field: string(instrument), Message: "formula data is missing " + name}
			}
			if len(fields[name]) < len(series.Dates) {
				return nil, &ValidationError{Field: string(instrument), Message: name + " has fewer values than dates"}
			}
		}
		bars := make([]FormulaBar, len(series.Dates))
		for index, date := range series.Dates {
			values := make([]float64, len(required))
			for fieldIndex, name := range required {
				value, err := strconv.ParseFloat(fields[name][index].Raw, 64)
				if err != nil {
					return nil, &ValidationError{Field: fmt.Sprintf("%s.%s[%d]", instrument, name, index), Message: "must be numeric"}
				}
				values[fieldIndex] = math.Round(value*1_000_000) / 1_000_000
			}
			bars[index] = FormulaBar{Date: formulaDate(date, series.Times, index), Amount: values[0], Volume: values[1], Close: values[2], Open: values[3], High: values[4], Low: values[5]}
		}
		result[instrument] = bars
	}
	return result, nil
}

func formulaDate(date string, times []string, index int) string {
	formats := []string{"20060102", "20060102150405", "2006-01-02", "2006-01-02 15:04:05"}
	text := date
	if index < len(times) && strings.Trim(times[index], "0 ") != "" && len(date) == 8 {
		timeText := strings.TrimSpace(times[index])
		if len(timeText) < 6 {
			timeText = strings.Repeat("0", 6-len(timeText)) + timeText
		}
		text = date + timeText
	}
	for _, format := range formats {
		if parsed, err := time.ParseInLocation(format, text, time.Local); err == nil {
			return parsed.Format("2006-01-02 15:04:05")
		}
	}
	return date
}

type FormulaSetDataRequest struct {
	Instrument Instrument
	Period     Period
	Bars       []FormulaBar
	Count      int
	Adjustment int
}

func (session *Session) FormulaSetData(ctx context.Context, request FormulaSetDataRequest) (Response, error) {
	if err := validateNonEmpty("instrument", string(request.Instrument)); err != nil {
		return Response{}, err
	}
	if request.Period == "" {
		request.Period = PeriodDay
	}
	count := request.Count
	if count == 0 {
		count = len(request.Bars)
	}
	if count < 1 || count > 24000 {
		return Response{}, &ValidationError{Field: "count", Message: "must be within 1..24000"}
	}
	if len(request.Bars) < count {
		return Response{}, &ValidationError{Field: "bars", Message: fmt.Sprintf("has %d rows, need %d", len(request.Bars), count)}
	}
	return session.invoke(ctx, CapabilityFormulaSetData, map[string]any{
		"type": 0, "stock_code": string(request.Instrument), "stock_period": string(request.Period),
		"stock_data": request.Bars[:count], "count": count, "dividend_type": request.Adjustment,
	})
}

type FormulaSetDataInfoRequest struct {
	Instrument Instrument
	Period     Period
	Start      time.Time
	End        time.Time
	Count      int
	Adjustment int
}

func (session *Session) FormulaSetDataInfo(ctx context.Context, request FormulaSetDataInfoRequest) (Response, error) {
	return session.FormulaSetDataInfoWithTimeStrings(ctx, request, formatTDXTime(request.Start), formatTDXTime(request.End))
}

// FormulaSetDataInfoWithTimeStrings preserves the native count-mode date
// spelling. The explicit strings supersede Start and End on the typed request.
func (session *Session) FormulaSetDataInfoWithTimeStrings(ctx context.Context, request FormulaSetDataInfoRequest, start, end string) (Response, error) {
	if err := validateNonEmpty("instrument", string(request.Instrument)); err != nil {
		return Response{}, err
	}
	if request.Period == "" {
		request.Period = PeriodDay
	}
	if request.Count > 24000 {
		return Response{}, &ValidationError{Field: "count", Message: "must not exceed 24000"}
	}
	count := request.Count
	if count == 0 {
		if start == "" && end == "" {
			count = -1
		}
	}
	if count < -2 {
		count = -2
	}
	return session.invoke(ctx, CapabilityFormulaSetDataInfo, map[string]any{
		"type": 1, "stock_code": string(request.Instrument), "stock_period": string(request.Period),
		"start_time": start, "end_time": end, "count": count, "dividend_type": request.Adjustment,
	})
}

func (session *Session) FormulaData(ctx context.Context) (RawValue, error) {
	response, err := session.invoke(ctx, CapabilityFormulaData, map[string]any{"type": 2})
	if err != nil {
		return nil, err
	}
	return valueRaw(response), nil
}

type RunFormulaRequest struct {
	Type      FormulaType
	Name      string
	Arguments string
	XSFlag    int
}

func (session *Session) RunFormula(ctx context.Context, request RunFormulaRequest) (RawValue, error) {
	response, err := session.RunFormulaRaw(ctx, request)
	if err != nil {
		return nil, err
	}
	return valueRaw(response), nil
}

// RunFormulaRaw preserves the complete native formula envelope, including
// result sets returned in Data or alongside Value. It uses this session's lease.
func (session *Session) RunFormulaRaw(ctx context.Context, request RunFormulaRequest) (Response, error) {
	if request.Type < FormulaIndicator || request.Type > FormulaExpert {
		return Response{}, &ValidationError{Field: "type", Message: "formula execution type must be 0, 1, or 2"}
	}
	if err := validateNonEmpty("name", request.Name); err != nil {
		return Response{}, err
	}
	arguments, err := parseFormulaArguments(request.Arguments)
	if err != nil {
		return Response{}, err
	}
	return session.invoke(ctx, CapabilityRunFormula, map[string]any{
		"type": 3, "formula_type": int(request.Type), "formula_name": request.Name,
		"formula_arg": arguments, "xsflag": request.XSFlag,
	})
}
func (session *Session) RunIndicator(ctx context.Context, name, arguments string, xsFlag int) (RawValue, error) {
	return session.runFormulaAlias(ctx, CapabilityRunIndicator, FormulaIndicator, name, arguments, xsFlag)
}
func (session *Session) RunSelector(ctx context.Context, name, arguments string) (RawValue, error) {
	return session.runFormulaAlias(ctx, CapabilityRunSelector, FormulaSelector, name, arguments, -1)
}
func (session *Session) RunExpert(ctx context.Context, name, arguments string) (RawValue, error) {
	return session.runFormulaAlias(ctx, CapabilityRunExpert, FormulaExpert, name, arguments, -1)
}
func (session *Session) runFormulaAlias(ctx context.Context, capability CapabilityID, formulaType FormulaType, name, arguments string, xsFlag int) (RawValue, error) {
	if err := validateNonEmpty("name", name); err != nil {
		return nil, err
	}
	parsed, err := parseFormulaArguments(arguments)
	if err != nil {
		return nil, err
	}
	response, err := session.invoke(ctx, capability, map[string]any{"type": 3, "formula_type": int(formulaType), "formula_name": name, "formula_arg": parsed, "xsflag": xsFlag})
	if err != nil {
		return nil, err
	}
	return valueRaw(response), nil
}

func parseFormulaArguments(arguments string) ([]any, error) {
	parts := strings.Split(arguments, ",")
	result := make([]any, 0, min(len(parts), 16))
	for _, part := range parts {
		if len(result) == 16 {
			break
		}
		part = strings.TrimSpace(part)
		if part == "" {
			result = append(result, nil)
			continue
		}
		value, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return nil, &ValidationError{Field: "arguments", Message: fmt.Sprintf("%q is not numeric", part)}
		}
		result = append(result, value)
	}
	return result, nil
}

type FormulaBatchRequest struct {
	Type        FormulaType
	Name        string
	Arguments   string
	ReturnCount int
	ReturnDate  bool
	XSFlag      int
	Instruments []Instrument
	Period      Period
	Start       time.Time
	End         time.Time
	Count       int
	Adjustment  int
}

func (client *Client) RunFormulaBatch(ctx context.Context, request FormulaBatchRequest) (RawValue, error) {
	return client.runFormulaBatch(ctx, CapabilityRunFormulaBatch, request)
}
func (client *Client) RunSelectorBatch(ctx context.Context, request FormulaBatchRequest) (RawValue, error) {
	request.Type = FormulaSelector
	return client.runFormulaBatch(ctx, CapabilityRunSelectorBatch, request)
}
func (client *Client) RunIndicatorBatch(ctx context.Context, request FormulaBatchRequest) (RawValue, error) {
	request.Type = FormulaIndicator
	return client.runFormulaBatch(ctx, CapabilityRunIndicatorBatch, request)
}
func (client *Client) RunExpertBatch(ctx context.Context, request FormulaBatchRequest) (RawValue, error) {
	request.Type = FormulaExpert
	return client.runFormulaBatch(ctx, CapabilityRunExpertBatch, request)
}
func (client *Client) runFormulaBatch(ctx context.Context, capability CapabilityID, request FormulaBatchRequest) (RawValue, error) {
	response, err := client.invokeFormulaBatch(ctx, capability, request)
	if err != nil {
		return nil, err
	}
	return formulaBatchRaw(response)
}

// RunSelectorBatchRaw preserves the native result order and envelope for
// consumers that need to distinguish flattened and Value-wrapped data.
func (client *Client) RunSelectorBatchRaw(ctx context.Context, request FormulaBatchRequest) (Response, error) {
	request.Type = FormulaSelector
	return client.invokeFormulaBatch(ctx, CapabilityRunSelectorBatch, request)
}
func (client *Client) invokeFormulaBatch(ctx context.Context, capability CapabilityID, request FormulaBatchRequest) (Response, error) {
	if request.Type < FormulaIndicator || request.Type > FormulaExpert {
		return Response{}, &ValidationError{Field: "type", Message: "must be 0, 1, or 2"}
	}
	if err := validateNonEmpty("name", request.Name); err != nil {
		return Response{}, err
	}
	if err := validateInstruments("instruments", request.Instruments); err != nil {
		return Response{}, err
	}
	if request.Period == "" {
		request.Period = PeriodDay
	}
	arguments, err := parseFormulaArguments(request.Arguments)
	if err != nil {
		return Response{}, err
	}
	count := request.Count
	start, end := "", ""
	if count == 0 || count == -1 {
		start, end = formatTDXTime(request.Start), formatTDXTime(request.End)
		if start == "" && end == "" {
			count = -1
		}
	}
	if count < -2 {
		count = -2
	}
	returnCount := request.ReturnCount
	if returnCount == 0 {
		returnCount = 1
	}
	if returnCount < 0 {
		return Response{}, &ValidationError{Field: "returnCount", Message: "must not be negative"}
	}
	return client.invoke(ctx, capability, map[string]any{
		"type": 4, "formula_name": request.Name, "formula_arg": arguments, "formula_type": int(request.Type),
		"xsflag": request.XSFlag, "return_count": returnCount, "return_date": request.ReturnDate,
		"stock_list": instrumentStrings(request.Instruments), "stock_period": string(request.Period),
		"start_time": start, "end_time": end, "count": count, "dividend_type": request.Adjustment,
	})
}

// formulaBatchRaw accepts both response shapes observed from TdxFuncMain.
// Most tqcenter calls wrap their result in Value, while formula_process_mul
// returns each requested instrument directly beside ErrorId.
func formulaBatchRaw(response Response) (RawValue, error) {
	if !RawValue(response.Value).IsNull() {
		return valueRaw(response), nil
	}
	result := make(map[string]json.RawMessage, len(response.Fields))
	for key, value := range response.Fields {
		switch key {
		case "ErrorId", "Error", "Msg", "Value":
			continue
		default:
			result[key] = append(json.RawMessage(nil), value...)
		}
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("encode flattened TDX formula batch response: %w", err)
	}
	return RawValue(encoded), nil
}

func (client *Client) Formulas(ctx context.Context, formulaType FormulaType) (RawValue, error) {
	if formulaType < FormulaIndicator || formulaType > FormulaLogicalSelection {
		return nil, &ValidationError{Field: "formulaType", Message: "must be within 0..5"}
	}
	return client.rawCall(ctx, CapabilityFormulaList, map[string]any{"type": 5, "formula_type": int(formulaType)})
}
func (client *Client) FormulaInfo(ctx context.Context, formulaType FormulaType, code string) (RawValue, error) {
	if formulaType < FormulaIndicator || formulaType > FormulaLogicalSelection {
		return nil, &ValidationError{Field: "formulaType", Message: "must be within 0..5"}
	}
	if err := validateNonEmpty("code", code); err != nil {
		return nil, err
	}
	return client.rawCall(ctx, CapabilityFormulaInfo, map[string]any{"type": 6, "formula_type": int(formulaType), "formula_code": code})
}
