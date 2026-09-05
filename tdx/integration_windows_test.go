//go:build windows

package tdx

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"
)

func realClient(t *testing.T) *Client {
	t.Helper()
	if os.Getenv("TDX_GO_INTEGRATION") != "1" {
		t.Skip("set TDX_GO_INTEGRATION=1 to use the installed TDX client")
	}
	config := DefaultConfig()
	if worker := os.Getenv("TDX_GO_WORKER"); worker != "" {
		config.WorkerPath = worker
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	client, err := Open(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer closeCancel()
		if err := client.Close(closeCtx); err != nil {
			t.Error(err)
		}
	})
	return client
}

func TestRealFormulaBatchResults(t *testing.T) {
	client := realClient(t)
	for _, formula := range []struct{ name, arguments string }{
		{"MACD", "12,26,9"}, {"市盈率", ""}, {"市净率", ""},
	} {
		t.Run(formula.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			instruments := []Instrument{"000001.SZ", "600519.SH"}
			value, err := client.RunIndicatorBatch(ctx, FormulaBatchRequest{
				Name: formula.name, Arguments: formula.arguments, Instruments: instruments,
				Period: PeriodDay, Count: 20, ReturnCount: 3, ReturnDate: true, XSFlag: -1,
			})
			if err != nil {
				t.Fatal(err)
			}
			var results map[Instrument]map[string][]struct {
				Date  string  `json:"Date"`
				Value Decimal `json:"Value"`
			}
			if err := json.Unmarshal(value, &results); err != nil {
				t.Fatalf("decode formula result: %v; result=%s", err, value)
			}
			if len(results) != len(instruments) {
				t.Fatalf("got %d instruments, want %d: %s", len(results), len(instruments), value)
			}
			for _, instrument := range instruments {
				outputs := results[instrument]
				if len(outputs) == 0 {
					t.Fatalf("missing outputs for %s: %s", instrument, value)
				}
				for output, points := range outputs {
					if len(points) != 3 {
						t.Fatalf("%s/%s has %d points, want 3", instrument, output, len(points))
					}
					for _, point := range points {
						if point.Date == "" || !point.Value.Valid {
							t.Fatalf("%s/%s invalid point: %+v", instrument, output, point)
						}
					}
					t.Logf("%s/%s: %d dated numeric points, last date=%s", instrument, output, len(points), points[len(points)-1].Date)
				}
			}
		})
	}
}

func TestRealFourWorkerReadConcurrencyAndFormulaMetadata(t *testing.T) {
	client := realClient(t)
	stats := client.Stats()
	if stats.Ready != 4 {
		t.Fatalf("ready workers=%d, want 4: %#v", stats.Ready, stats)
	}
	runIDs := map[int32]bool{}
	pids := map[int]bool{}
	for _, worker := range stats.Workers {
		runIDs[worker.RunID] = true
		pids[worker.PID] = true
	}
	if len(runIDs) != 4 || len(pids) != 4 {
		t.Fatalf("workers are not isolated: %#v", stats.Workers)
	}

	start := make(chan struct{})
	errorsCh := make(chan error, 4)
	sessions := make([]*Session, 4)
	for index := range sessions {
		session, err := client.NewSession(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		sessions[index] = session
	}
	sessionSlots := map[int]bool{}
	sessionRunIDs := map[int32]bool{}
	for _, session := range sessions {
		metadata := session.Metadata()
		sessionSlots[metadata.Slot] = true
		sessionRunIDs[metadata.RunID] = true
	}
	if len(sessionSlots) != 4 || len(sessionRunIDs) != 4 {
		t.Fatalf("four leases are not distinct: slots=%v run_ids=%v", sessionSlots, sessionRunIDs)
	}
	var wait sync.WaitGroup
	for index, session := range sessions {
		wait.Add(1)
		go func(index int, session *Session) {
			defer wait.Done()
			<-start
			instrument := []Instrument{"600519.SH", "000001.SZ", "688318.SH", "300750.SZ"}[index]
			response, err := session.invoke(context.Background(), CapabilityMarketData, map[string]any{
				"type": 1, "stock_list": []string{string(instrument)}, "start_time": "", "end_time": formatTDXTime(time.Now()),
				"period": "1d", "dividend_type": "none", "count": 1, "stock_page_index": 0, "stock_page_size": 1,
			})
			if err != nil {
				errorsCh <- err
				return
			}
			if len(response.Fields) == 0 {
				errorsCh <- errors.New("empty stock info")
				return
			}
			var values map[string]json.RawMessage
			if json.Unmarshal(response.Value, &values) != nil || values[string(instrument)] == nil || len(values) != 1 {
				errorsCh <- errors.New("market-data response crossed worker requests")
			}
		}(index, session)
	}
	close(start)
	wait.Wait()
	for _, session := range sessions {
		_ = session.Close()
	}
	close(errorsCh)
	for err := range errorsCh {
		t.Fatal(err)
	}

	formulas, err := client.Formulas(context.Background(), FormulaIndicator)
	if err != nil {
		t.Fatal(err)
	}
	if formulas.IsNull() {
		t.Fatal("formula list is null")
	}
	var indicatorList []json.RawMessage
	if err := json.Unmarshal(formulas, &indicatorList); err != nil || len(indicatorList) == 0 {
		t.Fatalf("indicator formula list is invalid: count=%d error=%v", len(indicatorList), err)
	}
	for _, formulaType := range []FormulaType{FormulaSelector, FormulaExpert} {
		list, listErr := client.Formulas(context.Background(), formulaType)
		if listErr != nil {
			t.Fatal(listErr)
		}
		var entries []json.RawMessage
		if json.Unmarshal(list, &entries) != nil || len(entries) == 0 {
			t.Fatalf("formula type %d list is empty or invalid", formulaType)
		}
	}
	info, err := client.FormulaInfo(context.Background(), FormulaIndicator, "MACD")
	if err != nil {
		t.Fatal(err)
	}
	if info.IsNull() {
		t.Fatal("MACD formula info is null")
	}
}

func TestRealDailyBarsAndPinnedFormulaSession(t *testing.T) {
	client := realClient(t)
	end := time.Now()
	data, err := client.MarketData(context.Background(), MarketDataRequest{Instruments: []Instrument{"600519.SH"}, Fields: []FieldCode{"Open", "High", "Low", "Close", "Volume", "Amount"}, Period: PeriodDay, End: end, Count: 5})
	if err != nil {
		t.Fatal(err)
	}
	series, exists := data.Series["600519.SH"]
	if !exists || len(series.Dates) == 0 {
		t.Fatalf("daily bars empty: %#v", data)
	}

	session, err := client.NewSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	before := session.Metadata()
	if _, err := session.FormulaSetDataInfo(context.Background(), FormulaSetDataInfoRequest{Instrument: "600519.SH", Period: PeriodDay, Count: 100}); err != nil {
		t.Fatal(err)
	}
	formulaData, err := session.FormulaData(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if formulaData.IsNull() {
		t.Fatal("formula data is null")
	}
	result, err := session.RunIndicator(context.Background(), "MACD", "12,26,9", -1)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsNull() {
		t.Fatal("formula result is null")
	}
	after := session.Metadata()
	if before.Slot != after.Slot || before.Generation != after.Generation || before.RunID != after.RunID {
		t.Fatalf("formula session moved workers: before=%#v after=%#v", before, after)
	}
}

func TestRealWorkerCrashIsIsolatedAndPoolRestoresCapacity(t *testing.T) {
	client := realClient(t)
	crashed, err := client.NewSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	survivor, err := client.NewSession(context.Background())
	if err != nil {
		_ = crashed.Close()
		t.Fatal(err)
	}
	before := crashed.Metadata()
	crashed.lease.Invalidate()
	if _, err := crashed.invoke(context.Background(), CapabilityStockInfo, map[string]any{"type": 2, "stock_code": "600519.SH"}); err == nil {
		t.Fatal("invalidated session unexpectedly succeeded")
	}
	_ = crashed.Close()

	if _, err := survivor.invoke(context.Background(), CapabilityStockInfo, map[string]any{"type": 2, "stock_code": "000001.SZ"}); err != nil {
		_ = survivor.Close()
		t.Fatalf("surviving worker failed: %v", err)
	}
	_ = survivor.Close()

	deadline := time.Now().Add(15 * time.Second)
	for {
		stats := client.Stats()
		if stats.Ready == 4 {
			for _, worker := range stats.Workers {
				if worker.Slot == before.Slot {
					if worker.Generation <= before.Generation || worker.RunID == before.RunID {
						t.Fatalf("worker was not replaced: before=%#v after=%#v", before, worker)
					}
					return
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("pool did not return to four ready workers: %#v", stats)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRealReadOnlySurface(t *testing.T) {
	client := realClient(t)
	ctx := context.Background()
	instrument := Instrument("688318.SH")
	end := time.Now()
	start := end.AddDate(0, 0, -30)
	check := func(name string, call func() error) {
		t.Run(name, func(t *testing.T) {
			if err := call(); err != nil {
				t.Fatal(err)
			}
		})
	}

	var market MarketData
	check("market_data", func() error {
		var err error
		market, err = client.MarketData(ctx, MarketDataRequest{Instruments: []Instrument{instrument}, Fields: []FieldCode{"Open", "High", "Low", "Close", "Volume", "Amount"}, Period: PeriodDay, End: end, Count: 5})
		return err
	})
	check("dividend_factors", func() error {
		_, err := client.DividendFactors(ctx, "600519.SH", end.AddDate(-2, 0, 0), end)
		return err
	})
	check("stock_info", func() error { _, err := client.StockInfo(ctx, instrument, nil); return err })
	check("market_snapshot", func() error { _, err := client.MarketSnapshot(ctx, instrument, nil); return err })
	check("sectors", func() error { _, err := client.Sectors(ctx, SectorListRequest{ListType: 1}); return err })
	check("user_sectors", func() error { _, err := client.UserSectors(ctx); return err })
	check("sector_members", func() error { _, err := client.SectorMembers(ctx, SectorMembersRequest{Code: "880660.SH"}); return err })
	check("financial_history", func() error {
		_, err := client.FinancialHistory(ctx, FinancialHistoryRequest{Instruments: []Instrument{instrument}, Fields: []FieldCode{"Fn193", "Fn194"}, Start: start, End: end})
		return err
	})
	check("financial_at", func() error {
		_, err := client.FinancialAt(ctx, DataAtRequest{Instruments: []Instrument{instrument}, Fields: []FieldCode{"Fn193"}})
		return err
	})
	check("stock_metric_history", func() error {
		_, err := client.StockMetricHistory(ctx, MetricHistoryRequest{Instruments: []Instrument{instrument}, Fields: []FieldCode{"GP3"}, Start: start, End: end})
		return err
	})
	check("stock_metrics_at", func() error {
		_, err := client.StockMetricsAt(ctx, DataAtRequest{Instruments: []Instrument{instrument}, Fields: []FieldCode{"GP1"}})
		return err
	})
	check("sector_metric_history", func() error {
		_, err := client.SectorMetricHistory(ctx, MetricHistoryRequest{Instruments: []Instrument{"880660.SH"}, Fields: []FieldCode{"BK9"}, Start: start, End: end})
		return err
	})
	check("sector_metrics_at", func() error {
		_, err := client.SectorMetricsAt(ctx, DataAtRequest{Instruments: []Instrument{"880660.SH"}, Fields: []FieldCode{"BK9"}})
		return err
	})
	check("market_metric_history", func() error {
		_, err := client.MarketMetricHistory(ctx, MarketMetricHistoryRequest{Fields: []FieldCode{"SC6"}, Start: start, End: end})
		return err
	})
	check("market_metrics_at", func() error { _, err := client.MarketMetricsAt(ctx, []FieldCode{"SC6"}, 0, 0); return err })
	check("stock_metrics", func() error {
		_, err := client.StockMetrics(ctx, []Instrument{instrument}, []FieldCode{"GO1"})
		return err
	})
	check("trading_calendar", func() error { _, err := client.TradingCalendar(ctx, "SH", start, end); return err })
	check("trading_dates", func() error { _, err := client.TradingDates(ctx, "SH", time.Time{}, end, 10); return err })
	check("instruments", func() error { _, err := client.Instruments(ctx, "5", 1); return err })
	check("convertible_bond", func() error { _, err := client.ConvertibleBondInfo(ctx, "118075.SH", nil); return err })
	check("ipo", func() error { _, err := client.IPOInfo(ctx, 2, 1); return err })
	check("more_info", func() error { _, err := client.MoreInfo(ctx, instrument, nil); return err })
	check("share_capital", func() error { _, err := client.ShareCapital(ctx, instrument, []time.Time{start, end}); return err })
	check("share_capital_range", func() error { _, err := client.ShareCapitalRange(ctx, instrument, start, end); return err })
	check("tracking_etfs", func() error { _, err := client.TrackingETFs(ctx, "950162.CSI"); return err })
	check("relations", func() error { _, err := client.InstrumentRelations(ctx, instrument); return err })
	check("price_volume", func() error { _, err := client.PriceVolume(ctx, []Instrument{instrument, "600519.SH"}); return err })
	check("formula_list", func() error { _, err := client.Formulas(ctx, FormulaIndicator); return err })
	check("formula_info", func() error { _, err := client.FormulaInfo(ctx, FormulaIndicator, "MACD"); return err })
	check("search", func() error { _, err := client.SearchInstruments(ctx, "茅台"); return err })
	check("ex_day", func() error { _, err := client.ExDayData(ctx, instrument, 1); return err })
	check("limit_data_known_issue", func() error { _, err := client.LimitData(ctx, []Instrument{instrument}); return err })

	check("formula_session_surface", func() error {
		session, err := client.NewSession(ctx)
		if err != nil {
			return err
		}
		defer session.Close()
		formatted, err := FormatFormulaData(market)
		if err != nil {
			return err
		}
		bars := formatted[instrument]
		if _, err := session.FormulaSetData(ctx, FormulaSetDataRequest{Instrument: instrument, Period: PeriodDay, Bars: bars}); err != nil {
			return err
		}
		if _, err := session.FormulaData(ctx); err != nil {
			return err
		}
		if _, err := session.RunFormula(ctx, RunFormulaRequest{Type: FormulaIndicator, Name: "MACD", Arguments: "12,26,9", XSFlag: -1}); err != nil {
			return err
		}
		if _, err := session.RunIndicator(ctx, "MACD", "12,26,9", -1); err != nil {
			return err
		}
		if _, err := session.RunSelector(ctx, "UPN", "3"); err != nil {
			return err
		}
		if _, err := session.RunExpert(ctx, "MACD", "12,26,9"); err != nil {
			return err
		}
		return nil
	})
	batch := FormulaBatchRequest{Name: "MACD", Arguments: "12,26,9", ReturnCount: 1, ReturnDate: true, XSFlag: -1, Instruments: []Instrument{instrument}, Period: PeriodDay, Count: 20}
	check("formula_batch", func() error { _, err := client.RunFormulaBatch(ctx, batch); return err })
	check("formula_indicator_batch", func() error { _, err := client.RunIndicatorBatch(ctx, batch); return err })
	selectorBatch := batch
	selectorBatch.Name, selectorBatch.Arguments = "UPN", "3"
	check("formula_selector_batch", func() error { _, err := client.RunSelectorBatch(ctx, selectorBatch); return err })
	check("formula_expert_batch", func() error { _, err := client.RunExpertBatch(ctx, batch); return err })

	check("realtime_subscription_lifecycle", func() error {
		subscription, err := client.SubscribeRealtime(ctx, []Instrument{instrument}, func(QuoteEvent) {})
		if err != nil {
			return err
		}
		return subscription.Close(ctx)
	})
}
