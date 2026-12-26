package tdx

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestRunFormulaRawPreservesEnvelope(t *testing.T) {
	ctx := context.Background()
	body := json.RawMessage(`{"ErrorId":"0","Data":[{"X":"3"}],"Value":[42]}`)
	b := &fakeBackend{responder: func(_ context.Context, in nativeInvocation) (json.RawMessage, error) {
		if in.Capability != CapabilityRunFormula {
			t.Fatalf("wrong capability %v", in.Capability)
		}
		return body, nil
	}}
	c := newClientWithBackend(Config{}, b)
	defer c.Close(ctx)
	s, e := c.NewSession(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for _, kind := range []FormulaType{FormulaIndicator, FormulaSelector, FormulaExpert} {
		r := RunFormulaRequest{Type: kind, Name: "TEST", Arguments: "2,3", XSFlag: -1}
		raw, e := s.RunFormulaRaw(ctx, r)
		if e != nil || string(raw.Raw) != string(body) || len(raw.Fields["Data"]) == 0 {
			t.Fatal(raw, e)
		}
		v, e := s.RunFormula(ctx, r)
		if e != nil || string(v) != "[42]" {
			t.Fatal(v, e)
		}
	}
	if b.nextLease.Load() != 1 {
		t.Fatal("session changed")
	}
	if _, e := s.RunFormulaRaw(ctx, RunFormulaRequest{Type: 42, Name: "x"}); e == nil {
		t.Fatal("invalid type accepted")
	}
	body = json.RawMessage(`{"ErrorId":"23","Error":"bad"}`)
	_, e = s.RunFormulaRaw(ctx, RunFormulaRequest{Name: "bad"})
	var v *VendorError
	if !errors.As(e, &v) || string(v.Raw) != string(body) {
		t.Fatal(e)
	}
	s.Close()
	if _, e = s.RunFormulaRaw(ctx, RunFormulaRequest{Name: "x"}); !errors.Is(e, ErrSessionReleased) {
		t.Fatal(e)
	}
}

func TestRunSelectorBatchRawPreservesOrder(t *testing.T) {
	body := json.RawMessage(`{"ErrorId":"0","600001.SH":{"X":[1]},"000001.SZ":{"X":[0]}}`)
	b := &fakeBackend{responder: func(_ context.Context, in nativeInvocation) (json.RawMessage, error) {
		if in.Capability != CapabilityRunSelectorBatch {
			t.Fatalf("wrong capability: %s", in.Capability)
		}
		return body, nil
	}}
	c := newClientWithBackend(Config{}, b)
	defer c.Close(context.Background())
	response, e := c.RunSelectorBatchRaw(context.Background(), FormulaBatchRequest{Name: "TEST", Instruments: []Instrument{"600001.SH", "000001.SZ"}})
	if e != nil || string(response.Raw) != string(body) {
		t.Fatal(response, e)
	}
}
func TestNativeSpellingPreserved(t *testing.T) {
	ctx := context.Background()
	b := &fakeBackend{responder: func(_ context.Context, in nativeInvocation) (json.RawMessage, error) {
		if in.Capability == CapabilityMarketData {
			return json.RawMessage(`{"ErrorId":"0","Value":{"000001.SZ":{"Date":["20261225"],"Close":["4.1"]}}}`), nil
		}
		return successResponse(in)
	}}
	c := newClientWithBackend(Config{}, b)
	defer c.Close(ctx)
	req := MarketDataRequest{Instruments: []Instrument{"000001.SZ"}, Period: "1M"}
	if _, e := c.MarketData(ctx, req); e == nil {
		t.Fatal("standard SDK unexpectedly accepted mixed case")
	}
	if _, e := c.MarketDataWithNativePeriod(ctx, req); e != nil {
		t.Fatal(e)
	}
	s, e := c.NewSession(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.FormulaSetDataInfoWithTimeStrings(ctx, FormulaSetDataInfoRequest{Instrument: "000001.SZ", Count: 30}, "", "20261225"); e != nil {
		t.Fatal(e)
	}
	for i, key := range []string{"period", "end_time"} {
		var q map[string]any
		if e = json.Unmarshal(b.calls[i].Payload, &q); e != nil || q[key] != []string{"1M", "20261225"}[i] {
			t.Fatal(q, e)
		}
	}
}

func TestNativeActionTimeStrings(t *testing.T) {
	b := &fakeBackend{responder: func(_ context.Context, in nativeInvocation) (json.RawMessage, error) { return successResponse(in) }}
	c := newClientWithBackend(Config{Safety: SafetyPolicy{AllowClientWrites: true}}, b)
	ctx := context.Background()
	defer c.Close(ctx)
	if _, e := c.SendWarningWithTimeStrings(ctx, WarningRequest{Instruments: []Instrument{"600000.SH"}, Count: 1}, []string{"20261225093500"}); e != nil {
		t.Fatal(e)
	}
	if _, e := c.SendBacktestDataWithTimeStrings(ctx, BacktestDataRequest{Instrument: "600000.SH", Count: 1}, []string{"20261225"}); e != nil {
		t.Fatal(e)
	}
	for i, want := range []string{"20261225093500", "20261225"} {
		var r struct {
			Times []string `json:"time_list"`
		}
		if e := json.Unmarshal(b.calls[i].Payload, &r); e != nil || len(r.Times) != 1 || r.Times[0] != want {
			t.Fatal(e, r)
		}
	}
}
func TestUpdateTemporarySectorRespectsPolicy(t *testing.T) {
	ctx := context.Background()
	b := &fakeBackend{responder: func(_ context.Context, in nativeInvocation) (json.RawMessage, error) { return successResponse(in) }}
	codes := []Instrument{"600000.SH"}
	c := newClientWithBackend(Config{}, b)
	if _, e := c.UpdateTemporarySector(ctx, codes, false); !errors.Is(e, ErrCapabilityDisabled) {
		t.Fatal(e)
	}
	c.Close(ctx)
	c = newClientWithBackend(Config{Safety: SafetyPolicy{AllowClientWrites: true}}, b)
	defer c.Close(ctx)
	if _, e := c.UpdateUserSector(ctx, "", codes, false); e == nil {
		t.Fatal("named sector accepted an empty name")
	}
	if _, e := c.UpdateTemporarySector(ctx, nil, false); e == nil {
		t.Fatal("missing stocks")
	}
	if _, e := c.UpdateTemporarySector(ctx, codes, false); e != nil {
		t.Fatal(e)
	}
	calls := b.callsFor(CapabilitySendUserBlock)
	if len(calls) != 1 {
		t.Fatalf("%d writes", len(calls))
	}
	var m map[string]any
	if e := json.Unmarshal(calls[0].Payload, &m); e != nil || m["block_code"] != "" || m["show"] != 0.0 || m["type"] != 1.0 {
		t.Fatal(m, e)
	}
}
