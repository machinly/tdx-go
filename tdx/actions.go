package tdx

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func (client *Client) SendMessage(ctx context.Context, message string) (Response, error) {
	return client.invoke(ctx, CapabilitySendMessage, map[string]any{"type": 2, "msg_str": message})
}

func (client *Client) SendFile(ctx context.Context, path string) (Response, error) {
	if err := validateNonEmpty("path", path); err != nil {
		return Response{}, err
	}
	return client.invoke(ctx, CapabilitySendFile, map[string]any{"type": 3, "file_path": path})
}

type WarningRequest struct {
	Instruments  []Instrument
	Times        []time.Time
	Prices       []string
	Closes       []string
	Volumes      []string
	BuySellFlags []string
	WarningTypes []string
	Reasons      []string
	Count        int
}

func (client *Client) SendWarning(ctx context.Context, request WarningRequest) (Response, error) {
	return client.SendWarningWithTimeStrings(ctx, request, nil)
}

// SendWarningWithTimeStrings preserves native date-only or compact timestamp
// strings. A nil list uses the standard conversion of request.Times.
func (client *Client) SendWarningWithTimeStrings(ctx context.Context, request WarningRequest, times []string) (Response, error) {
	if request.Count <= 0 {
		return Response{}, &ValidationError{Field: "count", Message: "must be greater than zero"}
	}
	if err := validateInstruments("instruments", request.Instruments); err != nil {
		return Response{}, err
	}
	if times == nil {
		times = actionTimeStrings(request.Times)
	}
	return client.invoke(ctx, CapabilitySendWarning, map[string]any{
		"type": 4, "stock_list": instrumentStrings(request.Instruments), "time_list": times,
		"price_list": request.Prices, "close_list": request.Closes, "volum_list": request.Volumes,
		"bs_flag_list": request.BuySellFlags, "warn_type_list": request.WarningTypes,
		"reason_list": request.Reasons, "count": request.Count,
	})
}

type BacktestDataRequest struct {
	Instrument Instrument
	Times      []time.Time
	Data       [][]string
	Count      int
}

func (client *Client) SendBacktestData(ctx context.Context, request BacktestDataRequest) (Response, error) {
	return client.SendBacktestDataWithTimeStrings(ctx, request, nil)
}

func actionTimeStrings(values []time.Time) []string {
	times := make([]string, len(values))
	for i, value := range values {
		times[i] = formatTDXTime(value)
	}
	return times
}

// SendBacktestDataWithTimeStrings preserves the caller's exact native time
// labels. A nil list uses the standard conversion of request.Times.
func (client *Client) SendBacktestDataWithTimeStrings(ctx context.Context, request BacktestDataRequest, times []string) (Response, error) {
	if err := validateNonEmpty("instrument", string(request.Instrument)); err != nil {
		return Response{}, err
	}
	if request.Count <= 0 {
		return Response{}, &ValidationError{Field: "count", Message: "must be greater than zero"}
	}
	if times == nil {
		times = actionTimeStrings(request.Times)
	}
	return client.invoke(ctx, CapabilitySendBacktestData, map[string]any{
		"type": 5, "stock_code": string(request.Instrument), "time_list": times, "data_list": request.Data, "count": request.Count,
	})
}

func (client *Client) UpdateUserSector(ctx context.Context, code string, instruments []Instrument, show bool) (Response, error) {
	if err := validateNonEmpty("code", code); err != nil {
		return Response{}, err
	}
	return client.invoke(ctx, CapabilitySendUserBlock, map[string]any{
		"type": 1, "block_code": code, "stock_list": instrumentStrings(instruments), "show": boolInt(show),
	})
}

// UpdateTemporarySector targets only the unnamed temporary selection.
// Named user sectors continue to require an explicit, non-empty code.
func (client *Client) UpdateTemporarySector(ctx context.Context, instruments []Instrument, show bool) (Response, error) {
	if err := validateInstruments("instruments", instruments); err != nil {
		return Response{}, err
	}
	return client.invoke(ctx, CapabilitySendUserBlock, map[string]any{
		"type": 1, "block_code": "", "stock_list": instrumentStrings(instruments), "show": boolInt(show),
	})
}

func (client *Client) RefreshCache(ctx context.Context, market string, force bool) (Response, error) {
	if strings.TrimSpace(market) == "" {
		market = "AG"
	}
	return client.invoke(ctx, CapabilityRefreshCache, map[string]any{"type": 16, "market": market, "force": force})
}

func (client *Client) RefreshKline(ctx context.Context, instruments []Instrument, period Period) (Response, error) {
	if err := validateInstruments("instruments", instruments); err != nil {
		return Response{}, err
	}
	if period != Period1Minute && period != Period5Minute && period != PeriodDay {
		return Response{}, &ValidationError{Field: "period", Message: "refresh supports only 1m, 5m, and 1d"}
	}
	return client.invoke(ctx, CapabilityRefreshKline, map[string]any{"type": 17, "stock_list": instrumentStrings(instruments), "period": string(period)})
}

func (client *Client) DownloadFile(ctx context.Context, instrument Instrument, at time.Time, downloadType int) (Response, error) {
	if instrument == "" {
		instrument = Instrument("688318.SH")
	}
	if at.IsZero() {
		at = time.Now()
	}
	if downloadType == 0 {
		downloadType = 1
	}
	return client.invoke(ctx, CapabilityDownloadFile, map[string]any{
		"type": 18, "stock_code": string(instrument), "down_time": formatTDXTime(at), "down_type": downloadType,
	})
}

func (client *Client) CreateSector(ctx context.Context, code, name string) (Response, error) {
	if err := validateNonEmpty("code", code); err != nil {
		return Response{}, err
	}
	if err := validateNonEmpty("name", name); err != nil {
		return Response{}, err
	}
	return client.invoke(ctx, CapabilityCreateSector, map[string]any{"type": 11, "block_code": code, "block_name": name})
}
func (client *Client) DeleteSector(ctx context.Context, code string) (Response, error) {
	if err := validateNonEmpty("code", code); err != nil {
		return Response{}, err
	}
	return client.invoke(ctx, CapabilityDeleteSector, map[string]any{"type": 12, "block_code": code})
}
func (client *Client) RenameSector(ctx context.Context, code, name string) (Response, error) {
	if err := validateNonEmpty("code", code); err != nil {
		return Response{}, err
	}
	if err := validateNonEmpty("name", name); err != nil {
		return Response{}, err
	}
	return client.invoke(ctx, CapabilityRenameSector, map[string]any{"type": 13, "block_code": code, "block_name": name})
}
func (client *Client) ClearSector(ctx context.Context, code string) (Response, error) {
	if err := validateNonEmpty("code", code); err != nil {
		return Response{}, err
	}
	return client.invoke(ctx, CapabilityClearSector, map[string]any{"type": 14, "block_code": code})
}

func (client *Client) ExecuteTDX(ctx context.Context, target string) (Response, error) {
	return client.invoke(ctx, CapabilityExecuteTDX, map[string]any{"type": 15, "url": target})
}

func (client *Client) SendSource(ctx context.Context, source string, handleType int) (Response, error) {
	if strings.TrimSpace(source) == "" {
		return Response{}, &ValidationError{Field: "source", Message: "must not be empty"}
	}
	if handleType < 0 || handleType > 2 {
		return Response{}, &ValidationError{Field: "handleType", Message: "must be 0, 1, or 2"}
	}
	payload := map[string]any{"type": 16, "py_code": source, "handle_type": handleType}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return Response{}, err
	}
	if len(encoded) > 9*1024*1024 {
		return Response{}, &ValidationError{Field: "source", Message: fmt.Sprintf("encoded request is %d bytes; maximum is 9 MiB", len(encoded))}
	}
	return client.invoke(ctx, CapabilitySendSource, payload)
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
