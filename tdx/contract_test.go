package tdx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeBackend struct {
	mu        sync.Mutex
	calls     []nativeInvocation
	responder func(context.Context, nativeInvocation) (json.RawMessage, error)
	closed    atomic.Bool
	nextLease atomic.Int32
}

func (backend *fakeBackend) record(invocation nativeInvocation) {
	backend.mu.Lock()
	backend.calls = append(backend.calls, invocation)
	backend.mu.Unlock()
}
func (backend *fakeBackend) Invoke(ctx context.Context, invocation nativeInvocation) (json.RawMessage, error) {
	backend.record(invocation)
	return backend.responder(ctx, invocation)
}
func (backend *fakeBackend) Acquire(ctx context.Context) (nativeLease, error) {
	if err := ctx.Err(); err != nil && backend.responder == nil {
		return nil, err
	}
	id := backend.nextLease.Add(1)
	return &fakeLease{backend: backend, events: make(chan json.RawMessage, 8), done: make(chan struct{}), metadata: workerMetadata{Slot: int(id), Generation: 1, PID: int(id) + 100, RunID: id}}, nil
}
func (backend *fakeBackend) Stats() PoolStats            { return PoolStats{Size: 4, Ready: 4} }
func (backend *fakeBackend) Close(context.Context) error { backend.closed.Store(true); return nil }
func (backend *fakeBackend) callsFor(capability CapabilityID) []nativeInvocation {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	var result []nativeInvocation
	for _, call := range backend.calls {
		if call.Capability == capability {
			result = append(result, call)
		}
	}
	return result
}

type fakeLease struct {
	backend     *fakeBackend
	events      chan json.RawMessage
	done        chan struct{}
	metadata    workerMetadata
	released    atomic.Bool
	invalidated atomic.Bool
}

func (lease *fakeLease) Invoke(ctx context.Context, invocation nativeInvocation) (json.RawMessage, error) {
	lease.backend.record(invocation)
	return lease.backend.responder(ctx, invocation)
}
func (lease *fakeLease) Events() <-chan json.RawMessage { return lease.events }
func (lease *fakeLease) Done() <-chan struct{}          { return lease.done }
func (lease *fakeLease) Err() error {
	select {
	case <-lease.done:
		return ErrWorkerLost
	default:
		return nil
	}
}
func (lease *fakeLease) Metadata() workerMetadata { return lease.metadata }
func (lease *fakeLease) Invalidate()              { lease.invalidated.Store(true) }
func (lease *fakeLease) Release()                 { lease.released.Store(true) }

func successResponse(invocation nativeInvocation) (json.RawMessage, error) {
	switch invocation.Capability {
	case CapabilityMarketData:
		return json.RawMessage(`{"ErrorId":"0","Value":{"600519.SH":{"Date":["20260820"],"Time":["0"],"Amount":["1.2"],"Volume":["3"],"Close":["4"],"Open":["5"],"High":["6"],"Low":["2"]}}}`), nil
	case CapabilityDividendFactors:
		return json.RawMessage(`{"ErrorId":"0","Date":["20260101"],"Type":["1"],"Value":[["1","2","3","4"]]}`), nil
	case CapabilityStockInfo:
		return json.RawMessage(`{"ErrorId":"0","Name":"贵州茅台","Code":"600519.SH"}`), nil
	case CapabilityMarketSnapshot:
		return json.RawMessage(`{"ErrorId":"0","Now":"1294.00","Volume":"100"}`), nil
	case CapabilityTradingCalendar, CapabilityTradingDates:
		return json.RawMessage(`{"ErrorId":"0","Date":["20260819","20260820"]}`), nil
	case CapabilityConvertibleBondInfo:
		return json.RawMessage(`{"ErrorId":"0","Value":[{"Code":"118075.SH"}]}`), nil
	case CapabilityMoreInfo:
		return json.RawMessage(`{"ErrorId":"0","Value":{"LimitUp":"10"}}`), nil
	case CapabilityStockAccount:
		return json.RawMessage(`{"ErrorId":"0","Value":"7"}`), nil
	case CapabilityRunFormulaBatch, CapabilityRunSelectorBatch, CapabilityRunIndicatorBatch, CapabilityRunExpertBatch:
		return json.RawMessage(`{"ErrorId":"0","600519.SH":{"OUTPUT2":[{"Date":"20260820","Value":"1"}]}}`), nil
	default:
		return json.RawMessage(`{"ErrorId":"0","Value":{}}`), nil
	}
}

type contractCase struct {
	id   CapabilityID
	call func(*testing.T, context.Context, *Client) error
}

func resultErr[T any](_ T, err error) error { return err }

func withSession(ctx context.Context, client *Client, call func(*Session) error) error {
	session, err := client.NewSession(ctx)
	if err != nil {
		return err
	}
	defer session.Close()
	return call(session)
}

func contractCases() []contractCase {
	instrument := Instrument("600519.SH")
	instruments := []Instrument{instrument}
	fields := []FieldCode{"Close"}
	date := time.Date(2026, 8, 20, 0, 0, 0, 0, time.Local)
	formulaBatch := FormulaBatchRequest{Name: "MACD", Arguments: "12,26,9", ReturnCount: 1, Instruments: instruments, Period: PeriodDay, Count: 10, XSFlag: -1}
	return []contractCase{
		{CapabilityInitialize, func(_ *testing.T, _ context.Context, client *Client) error {
			if client == nil {
				return errors.New("nil client")
			}
			return nil
		}},
		{CapabilityClose, func(_ *testing.T, ctx context.Context, client *Client) error { return client.Close(ctx) }},
		{CapabilityPriceDF, func(_ *testing.T, _ context.Context, _ *Client) error {
			_, err := NormalizeSeries(map[string]SeriesTable{"Close": {Dates: []time.Time{date}, Columns: []string{"x"}, Values: [][]Decimal{{NewDecimal("1")}}}}, "Close", nil)
			return err
		}},
		{CapabilityPrintToTDX, func(t *testing.T, ctx context.Context, client *Client) error {
			_, err := client.ExportTables(ctx, ExportTablesRequest{RootDir: t.TempDir(), Tables: []ExportTable{{Columns: []string{"Date", "Value"}, Rows: [][]any{{date, 1}}}}, XMLFilename: "probe.xml", JSONFilenames: []string{"probe.jsn"}})
			return err
		}},
		{CapabilityFilterDictByFields, func(_ *testing.T, _ context.Context, _ *Client) error {
			got := SelectFields(Record{"Close": json.RawMessage(`"1"`)}, []string{"close"})
			if len(got) != 1 {
				return errors.New("field not selected")
			}
			return nil
		}},
		{CapabilityMarketData, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.MarketData(ctx, MarketDataRequest{Fields: fields, Instruments: instruments, Period: PeriodDay, Start: date.AddDate(0, 0, -1), End: date, Count: -1}))
		}},
		{CapabilityDividendFactors, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.DividendFactors(ctx, instrument, date.AddDate(-1, 0, 0), date))
		}},
		{CapabilityStockInfo, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.StockInfo(ctx, instrument, fields))
		}},
		{CapabilityMarketSnapshot, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.MarketSnapshot(ctx, instrument, fields))
		}},
		{CapabilitySendMessage, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.SendMessage(ctx, "probe"))
		}},
		{CapabilitySendFile, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.SendFile(ctx, `C:\probe.txt`))
		}},
		{CapabilitySendWarning, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.SendWarning(ctx, WarningRequest{Instruments: instruments, Prices: []string{"1"}, Closes: []string{"1"}, Volumes: []string{"1"}, Count: 1}))
		}},
		{CapabilitySendBacktestData, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.SendBacktestData(ctx, BacktestDataRequest{Instrument: instrument, Times: []time.Time{date}, Data: [][]string{{"1"}}, Count: 1}))
		}},
		{CapabilitySendUserBlock, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.UpdateUserSector(ctx, "GO820", instruments, false))
		}},
		{CapabilitySectorList, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.Sectors(ctx, SectorListRequest{ListType: 1}))
		}},
		{CapabilityUserSector, func(_ *testing.T, ctx context.Context, c *Client) error { return resultErr(c.UserSectors(ctx)) }},
		{CapabilitySectorMembers, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.SectorMembers(ctx, SectorMembersRequest{Code: "880660.SH"}))
		}},
		{CapabilityFinancialData, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.FinancialHistory(ctx, FinancialHistoryRequest{Instruments: instruments, Fields: fields, Start: date.AddDate(-1, 0, 0), End: date}))
		}},
		{CapabilityFinancialDataAt, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.FinancialAt(ctx, DataAtRequest{Instruments: instruments, Fields: fields, Year: 2026, MMDD: 820}))
		}},
		{CapabilityStockMetricHistory, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.StockMetricHistory(ctx, MetricHistoryRequest{Instruments: instruments, Fields: fields, Start: date.AddDate(0, 0, -1), End: date}))
		}},
		{CapabilityStockMetricsAt, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.StockMetricsAt(ctx, DataAtRequest{Instruments: instruments, Fields: fields, Year: 2026, MMDD: 820}))
		}},
		{CapabilitySectorMetricHistory, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.SectorMetricHistory(ctx, MetricHistoryRequest{Instruments: instruments, Fields: fields, Start: date.AddDate(0, 0, -1), End: date}))
		}},
		{CapabilitySectorMetricsAt, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.SectorMetricsAt(ctx, DataAtRequest{Instruments: instruments, Fields: fields, Year: 2026, MMDD: 820}))
		}},
		{CapabilityMarketMetricHistory, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.MarketMetricHistory(ctx, MarketMetricHistoryRequest{Fields: fields, Start: date.AddDate(0, 0, -1), End: date}))
		}},
		{CapabilityMarketMetricsAt, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.MarketMetricsAt(ctx, fields, 2026, 820))
		}},
		{CapabilityStockMetrics, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.StockMetrics(ctx, instruments, fields))
		}},
		{CapabilityTradingCalendar, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.TradingCalendar(ctx, "SH", date.AddDate(0, 0, -10), date))
		}},
		{CapabilityTradingDates, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.TradingDates(ctx, "SH", time.Time{}, date, 10))
		}},
		{CapabilityStockList, func(_ *testing.T, ctx context.Context, c *Client) error { return resultErr(c.Instruments(ctx, "5", 1)) }},
		{CapabilitySubscribeQuote, func(_ *testing.T, ctx context.Context, c *Client) error {
			sub, err := c.SubscribeQuote(ctx, SubscribeQuoteRequest{Instrument: instrument, Period: PeriodDay, Count: 1}, func(QuoteEvent) {})
			if err != nil {
				return err
			}
			return sub.Close(ctx)
		}},
		{CapabilitySubscribeRealtime, func(_ *testing.T, ctx context.Context, c *Client) error {
			sub, err := c.SubscribeRealtime(ctx, instruments, func(QuoteEvent) {})
			if err != nil {
				return err
			}
			return sub.Close(ctx)
		}},
		{CapabilityUnsubscribeRealtime, func(_ *testing.T, ctx context.Context, c *Client) error {
			sub, err := c.SubscribeRealtime(ctx, instruments, func(QuoteEvent) {})
			if err != nil {
				return err
			}
			return sub.Close(ctx)
		}},
		{CapabilitySubscribedInstruments, func(_ *testing.T, _ context.Context, _ *Client) error {
			sub := &Subscription{instruments: instruments}
			if len(sub.Instruments()) != 1 {
				return errors.New("missing instrument")
			}
			return nil
		}},
		{CapabilityRefreshCache, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.RefreshCache(ctx, "AG", true))
		}},
		{CapabilityRefreshKline, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.RefreshKline(ctx, instruments, PeriodDay))
		}},
		{CapabilityDownloadFile, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.DownloadFile(ctx, instrument, date, 1))
		}},
		{CapabilityCreateSector, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.CreateSector(ctx, "GO820", "probe"))
		}},
		{CapabilityDeleteSector, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.DeleteSector(ctx, "GO820"))
		}},
		{CapabilityRenameSector, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.RenameSector(ctx, "GO820", "probe2"))
		}},
		{CapabilityClearSector, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.ClearSector(ctx, "GO820"))
		}},
		{CapabilityConvertibleBondInfo, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.ConvertibleBondInfo(ctx, "118075.SH", fields))
		}},
		{CapabilityIPOInfo, func(_ *testing.T, ctx context.Context, c *Client) error { return resultErr(c.IPOInfo(ctx, 2, 1)) }},
		{CapabilityFormulaFormatData, func(_ *testing.T, _ context.Context, _ *Client) error {
			_, err := FormatFormulaData(MarketData{Series: map[Instrument]InstrumentSeries{instrument: {Dates: []string{"20260820"}, Fields: map[FieldCode][]Scalar{"Amount": {{Raw: "1", Kind: ScalarNumber}}, "Volume": {{Raw: "1", Kind: ScalarNumber}}, "Close": {{Raw: "1", Kind: ScalarNumber}}, "Open": {{Raw: "1", Kind: ScalarNumber}}, "High": {{Raw: "1", Kind: ScalarNumber}}, "Low": {{Raw: "1", Kind: ScalarNumber}}}}}})
			return err
		}},
		{CapabilityFormulaSetData, func(_ *testing.T, ctx context.Context, c *Client) error {
			return withSession(ctx, c, func(s *Session) error {
				return resultErr(s.FormulaSetData(ctx, FormulaSetDataRequest{Instrument: instrument, Period: PeriodDay, Bars: []FormulaBar{{Date: "2026-08-20", Close: 1}}, Count: 1}))
			})
		}},
		{CapabilityFormulaSetDataInfo, func(_ *testing.T, ctx context.Context, c *Client) error {
			return withSession(ctx, c, func(s *Session) error {
				return resultErr(s.FormulaSetDataInfo(ctx, FormulaSetDataInfoRequest{Instrument: instrument, Period: PeriodDay, Count: 10}))
			})
		}},
		{CapabilityFormulaData, func(_ *testing.T, ctx context.Context, c *Client) error {
			return withSession(ctx, c, func(s *Session) error { return resultErr(s.FormulaData(ctx)) })
		}},
		{CapabilityRunFormula, func(_ *testing.T, ctx context.Context, c *Client) error {
			return withSession(ctx, c, func(s *Session) error {
				return resultErr(s.RunFormula(ctx, RunFormulaRequest{Type: FormulaIndicator, Name: "MACD", Arguments: "12,26,9", XSFlag: -1}))
			})
		}},
		{CapabilityRunIndicator, func(_ *testing.T, ctx context.Context, c *Client) error {
			return withSession(ctx, c, func(s *Session) error { return resultErr(s.RunIndicator(ctx, "MACD", "12,26,9", -1)) })
		}},
		{CapabilityRunSelector, func(_ *testing.T, ctx context.Context, c *Client) error {
			return withSession(ctx, c, func(s *Session) error { return resultErr(s.RunSelector(ctx, "UPN", "3")) })
		}},
		{CapabilityRunExpert, func(_ *testing.T, ctx context.Context, c *Client) error {
			return withSession(ctx, c, func(s *Session) error { return resultErr(s.RunExpert(ctx, "MACD", "12,26,9")) })
		}},
		{CapabilityMoreInfo, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.MoreInfo(ctx, instrument, fields))
		}},
		{CapabilityShareCapital, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.ShareCapital(ctx, instrument, []time.Time{date}))
		}},
		{CapabilityShareCapitalRange, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.ShareCapitalRange(ctx, instrument, date.AddDate(-1, 0, 0), date))
		}},
		{CapabilityRunFormulaBatch, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.RunFormulaBatch(ctx, formulaBatch))
		}},
		{CapabilityRunSelectorBatch, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.RunSelectorBatch(ctx, formulaBatch))
		}},
		{CapabilityRunIndicatorBatch, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.RunIndicatorBatch(ctx, formulaBatch))
		}},
		{CapabilityRunExpertBatch, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.RunExpertBatch(ctx, formulaBatch))
		}},
		{CapabilityTrackingETFs, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.TrackingETFs(ctx, "950162.CSI"))
		}},
		{CapabilityStockAccount, func(_ *testing.T, ctx context.Context, c *Client) error {
			account, err := c.OpenStockAccount(ctx, "", "stock")
			if err != nil {
				return err
			}
			return account.Close()
		}},
		{CapabilityStockAsset, func(_ *testing.T, ctx context.Context, c *Client) error {
			account, err := c.OpenStockAccount(ctx, "", "stock")
			if err != nil {
				return err
			}
			defer account.Close()
			return resultErr(account.Asset(ctx))
		}},
		{CapabilityStockOrders, func(_ *testing.T, ctx context.Context, c *Client) error {
			account, err := c.OpenStockAccount(ctx, "", "stock")
			if err != nil {
				return err
			}
			defer account.Close()
			return resultErr(account.Orders(ctx, "", false))
		}},
		{CapabilityStockPositions, func(_ *testing.T, ctx context.Context, c *Client) error {
			account, err := c.OpenStockAccount(ctx, "", "stock")
			if err != nil {
				return err
			}
			defer account.Close()
			return resultErr(account.Positions(ctx))
		}},
		{CapabilityOrderStock, func(_ *testing.T, ctx context.Context, c *Client) error {
			account, err := c.OpenStockAccount(ctx, "", "stock")
			if err != nil {
				return err
			}
			defer account.Close()
			return resultErr(account.PlaceOrder(ctx, PlaceOrderRequest{Instrument: instrument, Type: StockBuy, Volume: 100, PriceType: PriceMy, Price: 1}))
		}},
		{CapabilityCancelStockOrder, func(_ *testing.T, ctx context.Context, c *Client) error {
			account, err := c.OpenStockAccount(ctx, "", "stock")
			if err != nil {
				return err
			}
			defer account.Close()
			return resultErr(account.CancelOrder(ctx, instrument, "probe-order"))
		}},
		{CapabilityRelations, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.InstrumentRelations(ctx, instrument))
		}},
		{CapabilityExecuteTDX, func(_ *testing.T, ctx context.Context, c *Client) error { return resultErr(c.ExecuteTDX(ctx, "")) }},
		{CapabilityPriceVolume, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.PriceVolume(ctx, instruments))
		}},
		{CapabilityFormulaList, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.Formulas(ctx, FormulaIndicator))
		}},
		{CapabilityFormulaInfo, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.FormulaInfo(ctx, FormulaIndicator, "MACD"))
		}},
		{CapabilitySearchInstruments, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.SearchInstruments(ctx, "茅台"))
		}},
		{CapabilityExDayData, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.ExDayData(ctx, instrument, 1))
		}},
		{CapabilityLimitData, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.LimitData(ctx, instruments))
		}},
		{CapabilitySendSource, func(_ *testing.T, ctx context.Context, c *Client) error {
			return resultErr(c.SendSource(ctx, "print('probe')", 0))
		}},
	}
}

func testConfig() Config {
	config := DefaultConfig()
	config.DefaultTimeout = time.Second
	config.Safety = SafetyPolicy{AllowClientWrites: true, AllowAccountRead: true, AllowTrading: true, AllowSourceSend: true}
	return config
}

func TestCapabilityCatalogAndEveryInterfaceSuccessContract(t *testing.T) {
	cases := contractCases()
	if len(cases) != 73 {
		t.Fatalf("contract cases = %d, want 73", len(cases))
	}
	catalog := CapabilityCatalog()
	if len(catalog) != 73 {
		t.Fatalf("catalog = %d, want 73", len(catalog))
	}
	seen := map[CapabilityID]bool{}
	for _, item := range catalog {
		if seen[item.ID] {
			t.Fatalf("duplicate capability %s", item.ID)
		}
		seen[item.ID] = true
		if item.PythonName == "" || item.GoName == "" {
			t.Fatalf("incomplete descriptor %#v", item)
		}
	}
	for _, test := range cases {
		t.Run(string(test.id), func(t *testing.T) {
			backend := &fakeBackend{responder: func(_ context.Context, invocation nativeInvocation) (json.RawMessage, error) {
				return successResponse(invocation)
			}}
			client := newClientWithBackend(testConfig(), backend)
			if err := test.call(t, context.Background(), client); err != nil {
				t.Fatalf("success contract: %v", err)
			}
			descriptor, ok := Capability(test.id)
			if !ok {
				t.Fatalf("missing descriptor")
			}
			if descriptor.DLLExport == "" || test.id == CapabilityInitialize || test.id == CapabilityClose {
				return
			}
			calls := backend.callsFor(test.id)
			if len(calls) == 0 {
				t.Fatalf("interface did not invoke %s", test.id)
			}
			call := calls[len(calls)-1]
			if call.Export != descriptor.DLLExport {
				t.Fatalf("export=%s want %s", call.Export, descriptor.DLLExport)
			}
			if descriptor.HasType {
				var payload map[string]json.RawMessage
				if err := json.Unmarshal(call.Payload, &payload); err != nil {
					t.Fatal(err)
				}
				got, err := responseScalar(payload["type"])
				if err != nil {
					t.Fatalf("missing type: %v", err)
				}
				if got != fmt.Sprint(descriptor.VendorType) {
					t.Fatalf("type=%s want %d payload=%s", got, descriptor.VendorType, call.Payload)
				}
			}
		})
	}
}

func TestEveryDLLInterfaceErrorInvalidNullCancelTimeoutAndConcurrency(t *testing.T) {
	for _, test := range contractCases() {
		descriptor, _ := Capability(test.id)
		if descriptor.DLLExport == "" || test.id == CapabilityInitialize || test.id == CapabilityClose {
			continue
		}
		t.Run(string(test.id), func(t *testing.T) {
			run := func(name string, responder func(context.Context, nativeInvocation) (json.RawMessage, error), ctx context.Context, assert func(error) bool) {
				t.Run(name, func(t *testing.T) {
					backend := &fakeBackend{responder: func(callCtx context.Context, inv nativeInvocation) (json.RawMessage, error) {
						if inv.Capability == test.id {
							return responder(callCtx, inv)
						}
						return successResponse(inv)
					}}
					client := newClientWithBackend(testConfig(), backend)
					err := test.call(t, ctx, client)
					if !assert(err) {
						t.Fatalf("error=%v", err)
					}
				})
			}
			run("vendor_error", func(context.Context, nativeInvocation) (json.RawMessage, error) {
				return json.RawMessage(`{"ErrorId":"9","Error":"probe"}`), nil
			}, context.Background(), func(err error) bool { var vendor *VendorError; return errors.As(err, &vendor) && vendor.ErrorID == "9" })
			run("invalid_json", func(context.Context, nativeInvocation) (json.RawMessage, error) {
				return json.RawMessage(`not-json`), nil
			}, context.Background(), func(err error) bool { return errors.Is(err, ErrProtocol) })
			run("null_pointer_equivalent", func(context.Context, nativeInvocation) (json.RawMessage, error) { return nil, nil }, context.Background(), func(err error) bool { return errors.Is(err, ErrProtocol) })
			cancelCtx, cancel := context.WithCancel(context.Background())
			cancel()
			run("cancel", func(ctx context.Context, _ nativeInvocation) (json.RawMessage, error) { return nil, ctx.Err() }, cancelCtx, func(err error) bool { return errors.Is(err, context.Canceled) })
			timeoutCtx, timeoutCancel := context.WithTimeout(context.Background(), time.Millisecond)
			defer timeoutCancel()
			run("timeout", func(ctx context.Context, _ nativeInvocation) (json.RawMessage, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}, timeoutCtx, func(err error) bool { return errors.Is(err, context.DeadlineExceeded) })

			backend := &fakeBackend{responder: func(_ context.Context, inv nativeInvocation) (json.RawMessage, error) { return successResponse(inv) }}
			client := newClientWithBackend(testConfig(), backend)
			var wait sync.WaitGroup
			errorsCh := make(chan error, 8)
			for range 8 {
				wait.Add(1)
				go func() {
					defer wait.Done()
					if err := test.call(t, context.Background(), client); err != nil {
						errorsCh <- err
					}
				}()
			}
			wait.Wait()
			close(errorsCh)
			for err := range errorsCh {
				t.Fatalf("concurrent call: %v", err)
			}
		})
	}
}
