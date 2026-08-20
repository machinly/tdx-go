package tdx

import (
	"context"
	"time"
)

type FinancialHistoryRequest struct {
	Instruments []Instrument
	Fields      []FieldCode
	Start       time.Time
	End         time.Time
	ReportType  string
}

func (client *Client) FinancialHistory(ctx context.Context, request FinancialHistoryRequest) (RawValue, error) {
	if err := validateInstruments("instruments", request.Instruments); err != nil {
		return nil, err
	}
	end := request.End
	if end.IsZero() {
		end = time.Now()
	}
	reportType := request.ReportType
	if reportType == "" {
		reportType = "report_time"
	}
	return client.rawCall(ctx, CapabilityFinancialData, map[string]any{
		"type": 1, "stock_list": instrumentStrings(request.Instruments), "table_list": fieldStrings(request.Fields),
		"start_time": formatTDXTime(request.Start), "end_time": formatTDXTime(end), "report_type": reportType,
	})
}

type DataAtRequest struct {
	Instruments []Instrument
	Fields      []FieldCode
	Year        int
	MMDD        int
}

func (client *Client) FinancialAt(ctx context.Context, request DataAtRequest) (RawValue, error) {
	return client.professionalAt(ctx, CapabilityFinancialDataAt, 2, request)
}

type MetricHistoryRequest struct {
	Instruments []Instrument
	Fields      []FieldCode
	Start       time.Time
	End         time.Time
}

func (client *Client) StockMetricHistory(ctx context.Context, request MetricHistoryRequest) (RawValue, error) {
	return client.professionalHistory(ctx, CapabilityStockMetricHistory, 3, request)
}
func (client *Client) SectorMetricHistory(ctx context.Context, request MetricHistoryRequest) (RawValue, error) {
	return client.professionalHistory(ctx, CapabilitySectorMetricHistory, 5, request)
}
func (client *Client) professionalHistory(ctx context.Context, capability CapabilityID, vendorType int, request MetricHistoryRequest) (RawValue, error) {
	if err := validateInstruments("instruments", request.Instruments); err != nil {
		return nil, err
	}
	end := request.End
	if end.IsZero() {
		end = time.Now()
	}
	return client.rawCall(ctx, capability, map[string]any{
		"type": vendorType, "stock_list": instrumentStrings(request.Instruments), "table_list": fieldStrings(request.Fields),
		"start_time": formatTDXTime(request.Start), "end_time": formatTDXTime(end),
	})
}

func (client *Client) StockMetricsAt(ctx context.Context, request DataAtRequest) (RawValue, error) {
	return client.professionalAt(ctx, CapabilityStockMetricsAt, 4, request)
}
func (client *Client) SectorMetricsAt(ctx context.Context, request DataAtRequest) (RawValue, error) {
	return client.professionalAt(ctx, CapabilitySectorMetricsAt, 6, request)
}
func (client *Client) professionalAt(ctx context.Context, capability CapabilityID, vendorType int, request DataAtRequest) (RawValue, error) {
	if err := validateInstruments("instruments", request.Instruments); err != nil {
		return nil, err
	}
	return client.rawCall(ctx, capability, map[string]any{
		"type": vendorType, "stock_list": instrumentStrings(request.Instruments), "table_list": fieldStrings(request.Fields),
		"year": request.Year, "mmdd": request.MMDD,
	})
}

type MarketMetricHistoryRequest struct {
	Fields []FieldCode
	Start  time.Time
	End    time.Time
}

func (client *Client) MarketMetricHistory(ctx context.Context, request MarketMetricHistoryRequest) (RawValue, error) {
	end := request.End
	if end.IsZero() {
		end = time.Now()
	}
	return client.rawCall(ctx, CapabilityMarketMetricHistory, map[string]any{
		"type": 7, "code": "999999.SH", "table_list": fieldStrings(request.Fields),
		"start_time": formatTDXTime(request.Start), "end_time": formatTDXTime(end),
	})
}
func (client *Client) MarketMetricsAt(ctx context.Context, fields []FieldCode, year, mmdd int) (RawValue, error) {
	return client.rawCall(ctx, CapabilityMarketMetricsAt, map[string]any{
		"type": 8, "code": "999999.SH", "table_list": fieldStrings(fields), "year": year, "mmdd": mmdd,
	})
}
func (client *Client) StockMetrics(ctx context.Context, instruments []Instrument, fields []FieldCode) (RawValue, error) {
	if err := validateInstruments("instruments", instruments); err != nil {
		return nil, err
	}
	return client.rawCall(ctx, CapabilityStockMetrics, map[string]any{
		"type": 9, "stock_list": instrumentStrings(instruments), "table_list": fieldStrings(fields),
	})
}
