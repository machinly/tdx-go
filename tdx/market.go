package tdx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type MarketDataRequest struct {
	Fields      []FieldCode
	Instruments []Instrument
	Period      Period
	Start       time.Time
	End         time.Time
	Count       int
	Adjustment  Adjustment
	FillData    bool
}

type InstrumentSeries struct {
	Dates  []string
	Times  []string
	Fields map[FieldCode][]Scalar
}

type MarketData struct {
	Series map[Instrument]InstrumentSeries
	Errors map[Instrument]RawValue
	Raw    RawValue
}

func (client *Client) MarketData(ctx context.Context, request MarketDataRequest) (MarketData, error) {
	return client.marketData(ctx, request, request.Period)
}

// MarketDataWithNativePeriod accepts the vendor's case-insensitive period
// vocabulary and preserves the original spelling in the wire request.
func (client *Client) MarketDataWithNativePeriod(ctx context.Context, request MarketDataRequest) (MarketData, error) {
	return client.marketData(ctx, request, Period(strings.ToLower(string(request.Period))))
}

func (client *Client) marketData(ctx context.Context, request MarketDataRequest, validatedPeriod Period) (MarketData, error) {
	if err := validateInstruments("instruments", request.Instruments); err != nil {
		return MarketData{}, err
	}
	if request.Period == "" {
		return MarketData{}, &ValidationError{Field: "period", Message: "must not be empty"}
	}
	if !validPeriod(validatedPeriod) {
		return MarketData{}, &ValidationError{Field: "period", Message: fmt.Sprintf("unsupported period %q", request.Period)}
	}
	adjustment := request.Adjustment
	if adjustment == "" {
		adjustment = AdjustmentNone
	}
	end := request.End
	if end.IsZero() {
		end = time.Now()
	}
	startText := formatTDXTime(request.Start)
	if request.Count > 0 {
		startText = ""
	}
	response, err := client.invoke(ctx, CapabilityMarketData, map[string]any{
		"type": 1, "stock_list": instrumentStrings(request.Instruments),
		"start_time": startText, "end_time": formatTDXTime(end),
		"period": string(request.Period), "dividend_type": string(adjustment), "count": request.Count,
		"stock_page_index": 0, "stock_page_size": 100,
	})
	if err != nil {
		return MarketData{}, err
	}
	result, err := decodeMarketData(response, request.Fields, request.FillData)
	if err != nil {
		return MarketData{}, err
	}
	result.Raw = append(RawValue(nil), response.Raw...)
	return result, nil
}

func validPeriod(period Period) bool {
	switch period {
	case Period1Minute, Period5Minute, Period10Minute, Period15Minute, Period30Minute,
		Period1Hour, PeriodDay, PeriodWeek, PeriodMonth, PeriodQuarter, PeriodYear, Period45Day, PeriodTick:
		return true
	default:
		return false
	}
}

func decodeMarketData(response Response, selected []FieldCode, fill bool) (MarketData, error) {
	var source map[string]map[string]json.RawMessage
	if err := json.Unmarshal(response.Value, &source); err != nil {
		return MarketData{}, fmt.Errorf("decode market data: %w", err)
	}
	selectedSet := map[string]bool{}
	for _, field := range selected {
		if strings.TrimSpace(string(field)) != "" {
			selectedSet[strings.ToLower(string(field))] = true
		}
	}
	result := MarketData{Series: make(map[Instrument]InstrumentSeries), Errors: make(map[Instrument]RawValue)}
	for instrumentText, fields := range source {
		series := InstrumentSeries{Fields: make(map[FieldCode][]Scalar)}
		_ = json.Unmarshal(fields["Date"], &series.Dates)
		_ = json.Unmarshal(fields["Time"], &series.Times)
		for name, raw := range fields {
			if name == "Date" || name == "Time" || name == "ErrorId" || name == "Value" {
				continue
			}
			if len(selectedSet) > 0 && !selectedSet[strings.ToLower(name)] {
				continue
			}
			var items []json.RawMessage
			if err := json.Unmarshal(raw, &items); err != nil {
				continue
			}
			values := make([]Scalar, len(items))
			for index, item := range items {
				values[index] = scalarFromJSON(item)
			}
			if fill {
				fillScalars(values)
			}
			series.Fields[FieldCode(name)] = values
		}
		result.Series[Instrument(instrumentText)] = series
	}
	if rawErrors := response.Fields["Errors"]; len(rawErrors) > 0 {
		var errorsByStock map[string]json.RawMessage
		if json.Unmarshal(rawErrors, &errorsByStock) == nil {
			for instrument, raw := range errorsByStock {
				result.Errors[Instrument(instrument)] = append(RawValue(nil), raw...)
			}
		}
	}
	return result, nil
}

func fillScalars(values []Scalar) {
	last := Scalar{}
	for index := range values {
		if values[index].Kind == ScalarMissing && last.Kind != ScalarMissing {
			values[index] = last
		}
		if values[index].Kind != ScalarMissing {
			last = values[index]
		}
	}
	next := Scalar{}
	for index := len(values) - 1; index >= 0; index-- {
		if values[index].Kind == ScalarMissing && next.Kind != ScalarMissing {
			values[index] = next
		}
		if values[index].Kind != ScalarMissing {
			next = values[index]
		}
	}
}

type DividendFactor struct {
	Date       string
	Type       string
	Bonus      Decimal
	AllotPrice Decimal
	ShareBonus Decimal
	Allotment  Decimal
}

func (client *Client) DividendFactors(ctx context.Context, instrument Instrument, start, end time.Time) ([]DividendFactor, error) {
	if err := validateNonEmpty("instrument", string(instrument)); err != nil {
		return nil, err
	}
	if end.IsZero() {
		end = time.Now()
	}
	response, err := client.invoke(ctx, CapabilityDividendFactors, map[string]any{
		"type": 4, "stock_code": string(instrument), "start_time": formatTDXTime(start), "end_time": formatTDXTime(end),
	})
	if err != nil {
		return nil, err
	}
	var dates, types []string
	var values [][]json.RawMessage
	_ = json.Unmarshal(response.Fields["Date"], &dates)
	_ = json.Unmarshal(response.Fields["Type"], &types)
	_ = json.Unmarshal(response.Fields["Value"], &values)
	result := make([]DividendFactor, 0, len(dates))
	for index, date := range dates {
		if !start.IsZero() && date < start.Format("20060102") {
			continue
		}
		if !end.IsZero() && date > end.Format("20060102") {
			continue
		}
		factor := DividendFactor{Date: date}
		if index < len(types) {
			factor.Type = types[index]
		}
		if index < len(values) {
			row := values[index]
			if len(row) > 0 {
				factor.Bonus = decimalFromJSON(row[0])
			}
			if len(row) > 1 {
				factor.AllotPrice = decimalFromJSON(row[1])
			}
			if len(row) > 2 {
				factor.ShareBonus = decimalFromJSON(row[2])
			}
			if len(row) > 3 {
				factor.Allotment = decimalFromJSON(row[3])
			}
		}
		result = append(result, factor)
	}
	return result, nil
}

func decimalFromJSON(raw json.RawMessage) Decimal {
	var decimal Decimal
	if decimal.UnmarshalJSON(raw) != nil {
		return Decimal{Raw: string(bytes.TrimSpace(raw))}
	}
	return decimal
}

func (client *Client) StockInfo(ctx context.Context, instrument Instrument, fields []FieldCode) (Record, error) {
	return client.recordCall(ctx, CapabilityStockInfo, map[string]any{"type": 2, "stock_code": string(instrument)}, instrument, fields, false)
}

func (client *Client) MarketSnapshot(ctx context.Context, instrument Instrument, fields []FieldCode) (Record, error) {
	return client.recordCall(ctx, CapabilityMarketSnapshot, map[string]any{"type": 3, "stock_code": string(instrument)}, instrument, fields, false)
}

func (client *Client) recordCall(ctx context.Context, capability CapabilityID, payload map[string]any, instrument Instrument, fields []FieldCode, valueObject bool) (Record, error) {
	if err := validateNonEmpty("instrument", string(instrument)); err != nil {
		return nil, err
	}
	response, err := client.invoke(ctx, capability, payload)
	if err != nil {
		return nil, err
	}
	var record Record
	if valueObject {
		record, err = valueRecord(response)
	} else {
		record = response.Fields
	}
	if err != nil {
		return nil, err
	}
	delete(record, "ErrorId")
	delete(record, "Error")
	delete(record, "Msg")
	return SelectFields(record, fieldStrings(fields)), nil
}

type SectorListRequest struct{ ListType int }

func (client *Client) Sectors(ctx context.Context, request SectorListRequest) (RawValue, error) {
	return client.rawCall(ctx, CapabilitySectorList, map[string]any{"type": 5, "list_type": request.ListType})
}
func (client *Client) UserSectors(ctx context.Context) (RawValue, error) {
	return client.rawCall(ctx, CapabilityUserSector, map[string]any{"type": 19})
}

type SectorMembersRequest struct {
	Code      string
	BlockType int
	ListType  int
}

func (client *Client) SectorMembers(ctx context.Context, request SectorMembersRequest) (RawValue, error) {
	if err := validateNonEmpty("code", request.Code); err != nil {
		return nil, err
	}
	code := request.Code
	if request.BlockType == 1 {
		code = "BKCODE." + code
	}
	if request.BlockType == 2 {
		code = "QH." + code
	}
	return client.rawCall(ctx, CapabilitySectorMembers, map[string]any{"type": 6, "block_code": code, "block_type": request.BlockType, "list_type": request.ListType})
}

func (client *Client) TradingCalendar(ctx context.Context, market string, start, end time.Time) ([]string, error) {
	return client.tradingDates(ctx, CapabilityTradingCalendar, market, start, end, -1)
}
func (client *Client) TradingDates(ctx context.Context, market string, start, end time.Time, count int) ([]string, error) {
	return client.tradingDates(ctx, CapabilityTradingDates, market, start, end, count)
}
func (client *Client) tradingDates(ctx context.Context, capability CapabilityID, market string, start, end time.Time, count int) ([]string, error) {
	if err := validateNonEmpty("market", market); err != nil {
		return nil, err
	}
	response, err := client.invoke(ctx, capability, map[string]any{"type": 12, "market": market, "start_time": formatTDXTime(start), "end_time": formatTDXTime(end), "count": count})
	if err != nil {
		return nil, err
	}
	var dates []string
	if err := json.Unmarshal(response.Fields["Date"], &dates); err != nil {
		return nil, fmt.Errorf("decode trading dates: %w", err)
	}
	return dates, nil
}

func (client *Client) Instruments(ctx context.Context, market string, listType int) (RawValue, error) {
	if strings.TrimSpace(market) == "" {
		market = "5"
	}
	return client.rawCall(ctx, CapabilityStockList, map[string]any{"type": 0, "market": market, "list_type": listType})
}

func (client *Client) ConvertibleBondInfo(ctx context.Context, instrument Instrument, fields []FieldCode) (Record, error) {
	if err := validateNonEmpty("instrument", string(instrument)); err != nil {
		return nil, err
	}
	response, err := client.invoke(ctx, CapabilityConvertibleBondInfo, map[string]any{"type": 8, "stock_code": string(instrument)})
	if err != nil {
		return nil, err
	}
	var records []Record
	if err := json.Unmarshal(response.Value, &records); err != nil {
		return nil, fmt.Errorf("decode convertible-bond info: %w", err)
	}
	if len(records) == 0 {
		return nil, nil
	}
	return SelectFields(records[0], fieldStrings(fields)), nil
}

func (client *Client) IPOInfo(ctx context.Context, ipoType, ipoDate int) (RawValue, error) {
	return client.rawCall(ctx, CapabilityIPOInfo, map[string]any{"type": 9, "ipo_type": ipoType, "ipo_date": ipoDate})
}

func (client *Client) MoreInfo(ctx context.Context, instrument Instrument, fields []FieldCode) (Record, error) {
	return client.recordCall(ctx, CapabilityMoreInfo, map[string]any{"type": 20, "stock_code": string(instrument)}, instrument, fields, true)
}

func (client *Client) ShareCapital(ctx context.Context, instrument Instrument, dates []time.Time) (RawValue, error) {
	if err := validateNonEmpty("instrument", string(instrument)); err != nil {
		return nil, err
	}
	if len(dates) == 0 {
		return nil, &ValidationError{Field: "dates", Message: "must not be empty"}
	}
	dateList := make([]string, len(dates))
	for index, date := range dates {
		dateList[index] = date.Format("20060102")
	}
	return client.rawCall(ctx, CapabilityShareCapital, map[string]any{"type": 21, "stock_code": string(instrument), "date_list": dateList, "count": len(dateList), "gb_type": 0})
}
func (client *Client) ShareCapitalRange(ctx context.Context, instrument Instrument, start, end time.Time) (RawValue, error) {
	if err := validateNonEmpty("instrument", string(instrument)); err != nil {
		return nil, err
	}
	if end.IsZero() {
		end = time.Now()
	}
	return client.rawCall(ctx, CapabilityShareCapitalRange, map[string]any{"type": 21, "stock_code": string(instrument), "start_date": formatTDXTime(start), "end_date": formatTDXTime(end), "gb_type": 1})
}
func (client *Client) TrackingETFs(ctx context.Context, index Instrument) (RawValue, error) {
	if err := validateNonEmpty("index", string(index)); err != nil {
		return nil, err
	}
	return client.rawCall(ctx, CapabilityTrackingETFs, map[string]any{"type": 22, "zs_code": string(index)})
}
func (client *Client) InstrumentRelations(ctx context.Context, instrument Instrument) (RawValue, error) {
	if err := validateNonEmpty("instrument", string(instrument)); err != nil {
		return nil, err
	}
	return client.rawCall(ctx, CapabilityRelations, map[string]any{"type": 23, "stock_code": string(instrument)})
}
func (client *Client) PriceVolume(ctx context.Context, instruments []Instrument) (RawValue, error) {
	if err := validateInstruments("instruments", instruments); err != nil {
		return nil, err
	}
	return client.rawCall(ctx, CapabilityPriceVolume, map[string]any{"type": 24, "stock_list": instrumentStrings(instruments)})
}
func (client *Client) SearchInstruments(ctx context.Context, keyword string) (RawValue, error) {
	if err := validateNonEmpty("keyword", keyword); err != nil {
		return nil, err
	}
	return client.rawCall(ctx, CapabilitySearchInstruments, map[string]any{"type": 7, "key_word": keyword})
}
func (client *Client) ExDayData(ctx context.Context, instrument Instrument, count int) (RawValue, error) {
	if err := validateNonEmpty("instrument", string(instrument)); err != nil {
		return nil, err
	}
	if count <= 0 {
		return nil, &ValidationError{Field: "count", Message: "must be greater than zero"}
	}
	return client.rawCall(ctx, CapabilityExDayData, map[string]any{"type": 25, "stock_code": string(instrument), "count": count})
}
func (client *Client) LimitData(ctx context.Context, instruments []Instrument) (RawValue, error) {
	if err := validateInstruments("instruments", instruments); err != nil {
		return nil, err
	}
	return client.rawCall(ctx, CapabilityLimitData, map[string]any{"type": 26, "stock_list": instrumentStrings(instruments)})
}

func (client *Client) rawCall(ctx context.Context, capability CapabilityID, payload any) (RawValue, error) {
	response, err := client.invoke(ctx, capability, payload)
	if err != nil {
		return nil, err
	}
	return valueRaw(response), nil
}
